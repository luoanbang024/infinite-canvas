package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

var (
	ErrHNProviderPreflight     = errors.New("provider video request preflight rejected")
	ErrHNProviderNotFound      = errors.New("provider generation or task binding not found")
	ErrHNProviderAuth          = errors.New("provider authentication failed")
	ErrHNProviderTransient     = errors.New("provider temporarily unavailable")
	ErrHNProviderProtocol      = errors.New("provider response protocol rejected")
	ErrHNProviderStateConflict = errors.New("provider task state conflict")
	ErrHNProviderMedia         = errors.New("provider video media rejected")
	ErrHNProviderArchiveFailed = errors.New("provider video archive failed")
)

const hnMaxReferenceBytes int64 = 16 << 20

// HNVideoProviderStatus reports strictly non-secret readiness facts for UI/health checks.
type HNVideoProviderStatus struct {
	ProviderIdentity string `json:"providerIdentity"`
	Configured       bool   `json:"configured"`
	AuthMode         string `json:"authMode"`
	DefaultModel     string `json:"defaultModel"`
	DeliveryMode     string `json:"deliveryMode"`
	ProjectBound     bool   `json:"projectBound"`
	BucketBound      bool   `json:"bucketBound"`
}

// HNResolvedReferenceImage carries verified frozen image bytes loaded from hn/foundation.
type HNResolvedReferenceImage struct {
	ReferenceVersionID string
	Role               string
	MimeType           string
	SHA256             string
	Bytes              []byte
}

// HNVideoSubmitRequest is the verified input passed into a provider's Submit implementation.
type HNVideoSubmitRequest struct {
	Generation foundation.Generation
	References []HNResolvedReferenceImage
}

// HNVideoPollResult is a sanitized provider status observation.
// InlineVideo and GCSURI stay strictly backend-internal and are never serialized to clients.
type HNVideoPollResult struct {
	State          string // "queued" | "running" | "succeeded" | "failed" | "cancelled"
	Terminal       bool
	SafeErrorClass string
	InlineVideo    []byte
	InlineMime     string
	GCSURI         string
}

// HNVideoProvider abstracts any video generation backend (Google Interactions, MiniMax H3, etc.)
// behind a single at-most-once submit + poll + media-fetch contract.
type HNVideoProvider interface {
	Identity() string
	Status() HNVideoProviderStatus
	// PreflightSubmit validates local payload mapping and credential availability BEFORE
	// BeginSubmission commits SUBMITTING, so local/auth errors never burn a PREPARED generation.
	PreflightSubmit(ctx context.Context, req HNVideoSubmitRequest) error
	Submit(ctx context.Context, req HNVideoSubmitRequest) (SubmissionAcceptance, error)
	Poll(ctx context.Context, binding foundation.TaskBinding) (HNVideoPollResult, error)
	FetchMedia(ctx context.Context, binding foundation.TaskBinding, uri string) (io.ReadCloser, int64, string, error)
}

// HNProviderPollArchiveOutcome is the safe, non-secret response returned to the browser.
type HNProviderPollArchiveOutcome struct {
	TaskBindingID    string          `json:"taskBindingId"`
	GenerationID     string          `json:"generationId"`
	ProviderIdentity string          `json:"providerIdentity"`
	ProviderTaskID   string          `json:"providerTaskId"`
	State            string          `json:"state"`
	Terminal         bool            `json:"terminal"`
	PolledAt         string          `json:"polledAt"`
	SafeFailureClass string          `json:"safeFailureClass,omitempty"`
	Archive          *HNArchiveFacts `json:"archive,omitempty"`
}

// HNGenerationExecutionState is a read-only projection of a Generation's live lifecycle.
type HNGenerationExecutionState struct {
	ProjectID        string          `json:"projectId"`
	GenerationID     string          `json:"generationId"`
	Status           string          `json:"status"`
	SubmissionState  string          `json:"submissionState"`
	Frozen           bool            `json:"frozen"`
	FrozenHash       string          `json:"frozenHash,omitempty"`
	Model            string          `json:"model,omitempty"`
	ProviderIdentity string          `json:"providerIdentity,omitempty"`
	TaskBindingID    string          `json:"taskBindingId,omitempty"`
	ProviderTaskID   string          `json:"providerTaskId,omitempty"`
	BindingState     string          `json:"bindingState,omitempty"`
	LastPolledAt     string          `json:"lastPolledAt,omitempty"`
	ErrorClass       string          `json:"errorClass,omitempty"`
	Archive          *HNArchiveFacts `json:"archive,omitempty"`
}

type hnProviderSubmitAdapter struct {
	provider   HNVideoProvider
	references []HNResolvedReferenceImage
	frozenHash string
}

func (a hnProviderSubmitAdapter) Submit(ctx context.Context, g foundation.Generation) (SubmissionAcceptance, error) {
	if g.FrozenHash != a.frozenHash || g.Status != "SUBMITTING" || g.SubmissionState != "SUBMITTING" {
		return SubmissionAcceptance{}, ErrHNProviderStateConflict
	}
	return a.provider.Submit(ctx, HNVideoSubmitRequest{
		Generation: g,
		References: a.references,
	})
}

func loadVerifiedReferenceImages(w *foundation.Workspace, projectID string, bindings []foundation.ReferenceBinding) ([]HNResolvedReferenceImage, error) {
	if len(bindings) > 32 {
		return nil, ErrHNProviderPreflight
	}
	resolved := make([]HNResolvedReferenceImage, 0, len(bindings))
	for _, binding := range bindings {
		var ref foundation.ReferenceVersion
		if hnReadRecord(w, "reference_versions", binding.ReferenceVersionID, &ref) != nil {
			return nil, ErrHNProviderPreflight
		}
		if ref.ProjectID != projectID || ref.Kind != "image" || ref.SHA256 != binding.SHA256 || !hnHash.MatchString(ref.SHA256) || ref.ByteLength <= 0 || ref.ByteLength > hnMaxReferenceBytes {
			return nil, ErrHNProviderPreflight
		}
		path, err := w.Resolve(ref.RelativePath)
		if err != nil {
			return nil, ErrHNProviderPreflight
		}
		data, err := os.ReadFile(path)
		if err != nil || int64(len(data)) != ref.ByteLength {
			return nil, ErrHNProviderPreflight
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != ref.SHA256 {
			return nil, ErrHNProviderPreflight
		}
		mimeType := ref.MimeType
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		resolved = append(resolved, HNResolvedReferenceImage{
			ReferenceVersionID: ref.ID,
			Role:               binding.Role,
			MimeType:           mimeType,
			SHA256:             ref.SHA256,
			Bytes:              data,
		})
	}
	return resolved, nil
}

// SubmitHNProviderGeneration validates a frozen PREPARED generation using a read-only
// workspace open (never creating nonexistent project directories or reconciling unrelated
// SUBMITTING attempts), preflights provider payload/credentials before BeginSubmission,
// and executes a single at-most-once submission through SubmitFrozenGeneration.
func SubmitHNProviderGeneration(ctx context.Context, root, projectID, generationID string, provider HNVideoProvider) (foundation.TaskBinding, error) {
	if ctx == nil || provider == nil || !validHNReferenceName(projectID) || !validHNReferenceName(generationID) {
		return foundation.TaskBinding{}, ErrHNProviderPreflight
	}
	if err := ctx.Err(); err != nil {
		return foundation.TaskBinding{}, err
	}
	if !provider.Status().Configured {
		return foundation.TaskBinding{}, ErrHNGoogleUnconfigured
	}

	var g foundation.Generation
	var refs []HNResolvedReferenceImage
	err := func() error {
		hnReferenceWriter.Lock()
		defer hnReferenceWriter.Unlock()
		w, e := foundation.OpenExisting(root, projectID, true)
		if e != nil {
			return ErrHNProviderNotFound
		}
		defer w.Close()
		if hnReadRecord(w, "generations", generationID, &g) != nil {
			return ErrHNProviderNotFound
		}
		if g.ProjectID != projectID || !g.Frozen || g.Status != "PREPARED" || g.SubmissionState != "PREPARED" {
			return ErrHNProviderStateConflict
		}
		if g.ProviderIdentity != "" && g.ProviderIdentity != provider.Identity() {
			return ErrHNProviderPreflight
		}
		if _, e = w.FreezeGeneration(g.ID); e != nil {
			return ErrHNProviderPreflight
		}
		refs, e = loadVerifiedReferenceImages(w, projectID, g.ReferenceBindings)
		return e
	}()
	if err != nil {
		return foundation.TaskBinding{}, err
	}

	// Preflight wire-body mapping and backend credentials BEFORE committing SUBMITTING.
	if err := provider.PreflightSubmit(ctx, HNVideoSubmitRequest{
		Generation: g,
		References: refs,
	}); err != nil {
		return foundation.TaskBinding{}, err
	}

	binding, err := SubmitFrozenGeneration(ctx, root, projectID, generationID, hnProviderSubmitAdapter{
		provider:   provider,
		references: refs,
		frozenHash: g.FrozenHash,
	})
	if errors.Is(err, foundation.ErrSubmissionState) {
		return foundation.TaskBinding{}, ErrHNProviderStateConflict
	}
	return binding, err
}

// findArchivedResultForBinding locates an ARCHIVED Result strictly bound to the given taskBindingID.
// Local manual archives (TaskBindingID == "") never satisfy a provider binding lookup.
func findArchivedResultForBinding(w *foundation.Workspace, generationID, bindingID string) (*HNArchiveFacts, error) {
	rows, err := w.List("results")
	if err != nil {
		return nil, err
	}
	for _, raw := range rows {
		var r foundation.Result
		if json.Unmarshal(raw, &r) != nil {
			return nil, ErrHNProviderStateConflict
		}
		if r.GenerationID != generationID {
			continue
		}
		if bindingID != "" && r.TaskBindingID != bindingID {
			continue
		}
		if r.Status == "ARCHIVED" && r.ArchiveJobID != "" && hnHash.MatchString(r.SHA256) && r.ByteLength > 0 {
			var j foundation.ArchiveJob
			mimeType := "video/mp4"
			if hnReadRecord(w, "archive_jobs", r.ArchiveJobID, &j) == nil && j.ExpectedMime != "" {
				mimeType = j.ExpectedMime
			}
			return &HNArchiveFacts{
				ResultID:             r.ID,
				GenerationID:         r.GenerationID,
				ArchiveJobID:         r.ArchiveJobID,
				ResultStatus:         r.Status,
				ArchiveStatus:        "ARCHIVED",
				ArchivedRelativePath: r.ArchivedRelativePath,
				SHA256:               r.SHA256,
				ByteLength:           r.ByteLength,
				MimeType:             mimeType,
			}, nil
		}
	}
	return nil, nil
}

func findReusableProviderResult(w *foundation.Workspace, g foundation.Generation, b foundation.TaskBinding, videoMime string) (foundation.Result, foundation.ArchiveJob, error) {
	var res foundation.Result
	var job foundation.ArchiveJob
	rows, err := w.List("results")
	if err != nil {
		return res, job, ErrHNProviderStateConflict
	}
	for _, raw := range rows {
		var r foundation.Result
		if json.Unmarshal(raw, &r) != nil {
			return res, job, ErrHNProviderStateConflict
		}
		if r.GenerationID == g.ID && r.TaskBindingID == b.ID {
			if res.ID != "" || r.ProjectID != g.ProjectID || r.ProviderResultID != b.ProviderTaskID || r.ResultKind != "video" {
				return foundation.Result{}, foundation.ArchiveJob{}, ErrHNProviderStateConflict
			}
			res = r
		}
	}
	if res.ID != "" && res.ArchiveJobID != "" {
		if hnReadRecord(w, "archive_jobs", res.ArchiveJobID, &job) != nil {
			return foundation.Result{}, foundation.ArchiveJob{}, ErrHNProviderStateConflict
		}
		if job.ProjectID != g.ProjectID || job.ResultID != res.ID || job.GenerationID != g.ID || job.ExpectedMime != videoMime {
			return foundation.Result{}, foundation.ArchiveJob{}, ErrHNProviderStateConflict
		}
	}
	return res, job, nil
}

func validateVideoPayload(data []byte, declaredMime string) (string, string, error) {
	if len(data) == 0 || int64(len(data)) > HNArchiveMaxBytes {
		return "", "", ErrHNProviderMedia
	}
	detected := http.DetectContentType(data[:min(len(data), 512)])
	mimeType := ""
	switch detected {
	case "video/mp4", "video/webm":
		mimeType = detected
	default:
		// Accept ISO BMFF MP4 boxes (e.g. ftyp at offset 4) even if DetectContentType returns application/octet-stream.
		if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) {
			mimeType = "video/mp4"
		} else if len(data) >= 4 && bytes.Equal(data[0:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
			mimeType = "video/webm"
		}
	}
	if mimeType == "" {
		return "", "", ErrHNProviderMedia
	}
	if declaredMime != "" {
		cleanDeclared := strings.ToLower(strings.TrimSpace(strings.Split(declaredMime, ";")[0]))
		if cleanDeclared != mimeType && cleanDeclared != "application/octet-stream" {
			return "", "", ErrHNProviderMedia
		}
	}
	sum := sha256.Sum256(data)
	return mimeType, hex.EncodeToString(sum[:]), nil
}

func terminalStateFromErrorClass(errClass string) string {
	if strings.Contains(strings.ToUpper(errClass), "CANCEL") {
		return "cancelled"
	}
	return "failed"
}

// PollAndArchiveHNProviderTask polls a known BOUND TaskBinding once and, if the provider
// reports succeeded, validates and atomically archives the video into hn/foundation.
// Uses OpenExisting throughout so polling never creates workspaces or reconciles unrelated
// in-flight SUBMITTING generations in the same project.
func PollAndArchiveHNProviderTask(ctx context.Context, root, projectID, taskBindingID string, provider HNVideoProvider) (HNProviderPollArchiveOutcome, error) {
	if ctx == nil || provider == nil || !validHNReferenceName(projectID) || !validHNReferenceName(taskBindingID) {
		return HNProviderPollArchiveOutcome{}, ErrHNProviderPreflight
	}
	if err := ctx.Err(); err != nil {
		return HNProviderPollArchiveOutcome{}, err
	}
	if !provider.Status().Configured {
		return HNProviderPollArchiveOutcome{}, ErrHNGoogleUnconfigured
	}

	// Step 1: Read-only preflight snapshot (never reconciles an in-flight SUBMITTING attempt).
	var g foundation.Generation
	var b foundation.TaskBinding
	var existingArchive *HNArchiveFacts
	err := func() error {
		hnReferenceWriter.Lock()
		defer hnReferenceWriter.Unlock()
		w, e := foundation.OpenExisting(root, projectID, true)
		if e != nil {
			return ErrHNProviderNotFound
		}
		defer w.Close()
		if hnReadRecord(w, "task_bindings", taskBindingID, &b) != nil {
			return ErrHNProviderNotFound
		}
		if b.ProjectID != projectID || b.BindingState != "BOUND" || b.ProviderTaskID == "" {
			return ErrHNProviderStateConflict
		}
		if b.ProviderIdentity != "" && b.ProviderIdentity != provider.Identity() {
			return ErrHNProviderPreflight
		}
		if hnReadRecord(w, "generations", b.GenerationID, &g) != nil {
			return ErrHNProviderNotFound
		}
		if g.ProjectID != projectID || !g.Frozen || g.Status != "SUBMITTED" || g.SubmissionState != "SUBMITTED" {
			return ErrHNProviderStateConflict
		}
		existingArchive, e = findArchivedResultForBinding(w, g.ID, b.ID)
		return e
	}()
	if err != nil {
		return HNProviderPollArchiveOutcome{}, err
	}

	// Idempotent fast-path: already archived for this exact TaskBinding -> zero provider HTTP calls.
	if existingArchive != nil {
		return HNProviderPollArchiveOutcome{
			TaskBindingID:    b.ID,
			GenerationID:     g.ID,
			ProviderIdentity: provider.Identity(),
			ProviderTaskID:   b.ProviderTaskID,
			State:            "succeeded",
			Terminal:         true,
			PolledAt:         b.LastPolledAt,
			Archive:          existingArchive,
		}, nil
	}
	if b.ErrorClass != "" {
		return HNProviderPollArchiveOutcome{
			TaskBindingID:    b.ID,
			GenerationID:     g.ID,
			ProviderIdentity: provider.Identity(),
			ProviderTaskID:   b.ProviderTaskID,
			State:            terminalStateFromErrorClass(b.ErrorClass),
			Terminal:         true,
			PolledAt:         b.LastPolledAt,
			SafeFailureClass: b.ErrorClass,
		}, nil
	}

	// Step 2: Poll provider outside the workspace lock.
	poll, err := provider.Poll(ctx, b)
	if err != nil {
		return HNProviderPollArchiveOutcome{}, err
	}

	var videoBytes []byte
	var videoMime string
	var videoSHA string
	if poll.State == "succeeded" {
		if len(poll.InlineVideo) > 0 {
			videoBytes = poll.InlineVideo
			videoMime, videoSHA, err = validateVideoPayload(videoBytes, poll.InlineMime)
			if err != nil {
				return HNProviderPollArchiveOutcome{}, err
			}
		} else if poll.GCSURI != "" {
			rc, sizeHint, fetchedMime, fetchErr := provider.FetchMedia(ctx, b, poll.GCSURI)
			if fetchErr != nil {
				return HNProviderPollArchiveOutcome{}, fetchErr
			}
			if sizeHint > HNArchiveMaxBytes {
				rc.Close()
				return HNProviderPollArchiveOutcome{}, ErrHNProviderMedia
			}
			raw, readErr := io.ReadAll(io.LimitReader(rc, HNArchiveMaxBytes+1))
			rc.Close()
			if readErr != nil || int64(len(raw)) > HNArchiveMaxBytes {
				return HNProviderPollArchiveOutcome{}, ErrHNProviderMedia
			}
			videoBytes = raw
			videoMime, videoSHA, err = validateVideoPayload(videoBytes, fetchedMime)
			if err != nil {
				return HNProviderPollArchiveOutcome{}, err
			}
		} else {
			return HNProviderPollArchiveOutcome{}, ErrHNProviderProtocol
		}
	}

	// Step 3: Commit observation & atomic archive under writer lock via OpenExisting(readOnly=false),
	// preserving any unrelated SUBMITTING generations without triggering reconcileSubmissions().
	hnReferenceWriter.Lock()
	defer hnReferenceWriter.Unlock()
	w, err := foundation.OpenExisting(root, projectID, false)
	if err != nil {
		return HNProviderPollArchiveOutcome{}, ErrHNProviderStateConflict
	}
	defer w.Close()

	var currentG foundation.Generation
	var currentB foundation.TaskBinding
	if hnReadRecord(w, "generations", g.ID, &currentG) != nil || hnReadRecord(w, "task_bindings", b.ID, &currentB) != nil || !reflect.DeepEqual(currentG, g) || currentB.ProviderTaskID != b.ProviderTaskID || currentB.BindingState != "BOUND" {
		return HNProviderPollArchiveOutcome{}, ErrHNProviderStateConflict
	}

	// Prevent a late concurrent non-terminal poll from regressing an already-committed terminal state.
	if already, checkErr := findArchivedResultForBinding(w, currentG.ID, currentB.ID); checkErr == nil && already != nil {
		return HNProviderPollArchiveOutcome{
			TaskBindingID:    currentB.ID,
			GenerationID:     currentG.ID,
			ProviderIdentity: provider.Identity(),
			ProviderTaskID:   currentB.ProviderTaskID,
			State:            "succeeded",
			Terminal:         true,
			PolledAt:         currentB.LastPolledAt,
			Archive:          already,
		}, nil
	}
	if currentB.ErrorClass != "" {
		return HNProviderPollArchiveOutcome{
			TaskBindingID:    currentB.ID,
			GenerationID:     currentG.ID,
			ProviderIdentity: provider.Identity(),
			ProviderTaskID:   currentB.ProviderTaskID,
			State:            terminalStateFromErrorClass(currentB.ErrorClass),
			Terminal:         true,
			PolledAt:         currentB.LastPolledAt,
			SafeFailureClass: currentB.ErrorClass,
		}, nil
	}

	polledAt := time.Now().UTC().Format(time.RFC3339Nano)
	currentB.LastPolledAt = polledAt
	if poll.SafeErrorClass != "" {
		currentB.ErrorClass = poll.SafeErrorClass
	}
	if w.UpdateTaskBinding(currentB) != nil {
		return HNProviderPollArchiveOutcome{}, ErrHNProviderStateConflict
	}

	outcome := HNProviderPollArchiveOutcome{
		TaskBindingID:    currentB.ID,
		GenerationID:     currentG.ID,
		ProviderIdentity: provider.Identity(),
		ProviderTaskID:   currentB.ProviderTaskID,
		State:            poll.State,
		Terminal:         poll.Terminal,
		PolledAt:         polledAt,
		SafeFailureClass: poll.SafeErrorClass,
	}

	if poll.State != "succeeded" {
		return outcome, nil
	}

	res, job, err := findReusableProviderResult(w, currentG, currentB, videoMime)
	if err != nil {
		return outcome, err
	}
	if res.ID == "" {
		res, err = w.CreateResult(foundation.Result{
			GenerationID:     currentG.ID,
			TaskBindingID:    currentB.ID,
			ProviderResultID: currentB.ProviderTaskID,
			ResultKind:       "video",
		})
		if err != nil {
			return outcome, ErrHNProviderArchiveFailed
		}
	}
	if job.ID == "" {
		targetRel := "generated/" + currentG.ID + "/" + res.ID + "/media" + HNVideoExtension(videoMime)
		job, err = w.CreateArchive(res.ID, targetRel, videoMime)
		if err != nil {
			return outcome, ErrHNProviderArchiveFailed
		}
	}
	runErr := w.RunArchive(job.ID, bytes.NewReader(videoBytes), int64(len(videoBytes)), videoSHA)
	if hnReadRecord(w, "results", res.ID, &res) != nil || hnReadRecord(w, "archive_jobs", job.ID, &job) != nil {
		return outcome, ErrHNProviderArchiveFailed
	}
	facts := HNArchiveFacts{
		ResultID:             res.ID,
		GenerationID:         currentG.ID,
		ArchiveJobID:         job.ID,
		ResultStatus:         res.Status,
		ArchiveStatus:        job.Status,
		ArchivedRelativePath: res.ArchivedRelativePath,
		SHA256:               res.SHA256,
		ByteLength:           res.ByteLength,
		MimeType:             job.ExpectedMime,
	}
	outcome.Archive = &facts
	if runErr != nil || job.Status != "ARCHIVED" {
		return outcome, ErrHNProviderArchiveFailed
	}
	return outcome, nil
}

// GetHNGenerationExecutionState reads a Generation's current status, binding, and archive state
// without mutating or reconciling the workspace.
func GetHNGenerationExecutionState(root, projectID, generationID string) (HNGenerationExecutionState, error) {
	if !validHNReferenceName(projectID) || !validHNReferenceName(generationID) {
		return HNGenerationExecutionState{}, ErrHNProviderPreflight
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		return HNGenerationExecutionState{}, ErrHNProviderNotFound
	}
	defer w.Close()

	var g foundation.Generation
	if hnReadRecord(w, "generations", generationID, &g) != nil || g.ProjectID != projectID {
		return HNGenerationExecutionState{}, ErrHNProviderNotFound
	}

	state := HNGenerationExecutionState{
		ProjectID:        g.ProjectID,
		GenerationID:     g.ID,
		Status:           g.Status,
		SubmissionState:  g.SubmissionState,
		Frozen:           g.Frozen,
		FrozenHash:       g.FrozenHash,
		Model:            g.Model,
		ProviderIdentity: g.ProviderIdentity,
	}

	bindings, err := w.List("task_bindings")
	if err == nil {
		for _, raw := range bindings {
			var b foundation.TaskBinding
			if json.Unmarshal(raw, &b) == nil && b.GenerationID == g.ID {
				state.TaskBindingID = b.ID
				state.ProviderTaskID = b.ProviderTaskID
				state.BindingState = b.BindingState
				state.LastPolledAt = b.LastPolledAt
				state.ErrorClass = b.ErrorClass
				if state.ProviderIdentity == "" && b.ProviderIdentity != "" {
					state.ProviderIdentity = b.ProviderIdentity
				}
				break
			}
		}
	}

	if state.TaskBindingID != "" {
		if archive, err := findArchivedResultForBinding(w, g.ID, state.TaskBindingID); err == nil && archive != nil {
			state.Archive = archive
		}
	}
	return state, nil
}
