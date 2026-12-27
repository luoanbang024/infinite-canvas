package service

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"time"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

type HNWorkbenchShot struct {
	ID                  string `json:"id"`
	Label               string `json:"label"`
	SourceNodeID        string `json:"sourceNodeId,omitempty"`
	SelectedCandidateID string `json:"selectedCandidateId,omitempty"`
	CreatedAt           string `json:"createdAt"`
	UpdatedAt           string `json:"updatedAt"`
}

type HNWorkbenchGeneration struct {
	ID               string `json:"id"`
	NodeID           string `json:"nodeId,omitempty"`
	ShotID           string `json:"shotId,omitempty"`
	PromptPreview    string `json:"promptPreview"`
	Model            string `json:"model,omitempty"`
	ProviderIdentity string `json:"providerIdentity,omitempty"`
	Status           string `json:"status"`
	SubmissionState  string `json:"submissionState"`
	Frozen           bool   `json:"frozen"`
	FrozenHash       string `json:"frozenHash,omitempty"`
	ReferenceCount   int    `json:"referenceCount"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

type HNWorkbenchTaskBinding struct {
	ID               string `json:"id"`
	GenerationID     string `json:"generationId"`
	ProviderTaskID   string `json:"providerTaskId,omitempty"`
	ProviderIdentity string `json:"providerIdentity,omitempty"`
	BindingState     string `json:"bindingState"`
	LastPolledAt     string `json:"lastPolledAt,omitempty"`
	ErrorClass       string `json:"errorClass,omitempty"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

type HNWorkbenchResult struct {
	ID                   string   `json:"id"`
	GenerationID         string   `json:"generationId"`
	TaskBindingID        string   `json:"taskBindingId,omitempty"`
	ResultKind           string   `json:"resultKind"`
	Status               string   `json:"status"`
	ArchiveJobID         string   `json:"archiveJobId,omitempty"`
	ArchivedRelativePath string   `json:"archivedRelativePath,omitempty"`
	SHA256               string   `json:"sha256,omitempty"`
	ByteLength           int64    `json:"byteLength"`
	DurationSeconds      *float64 `json:"duration,omitempty"`
	MimeType             string   `json:"mimeType,omitempty"`
	CreatedAt            string   `json:"createdAt"`
}

type HNWorkbenchReference struct {
	ID                 string `json:"id"`
	LogicalReferenceID string `json:"logicalReferenceId"`
	Kind               string `json:"kind"`
	MimeType           string `json:"mimeType"`
	ByteLength         int64  `json:"byteLength"`
	SHA256             string `json:"sha256"`
	CreatedAt          string `json:"createdAt"`
}

type HNWorkbenchCandidate struct {
	ID                 string `json:"id"`
	ShotID             string `json:"shotId"`
	GenerationID       string `json:"generationId"`
	ResultID           string `json:"resultId"`
	Label              string `json:"label,omitempty"`
	AvailabilityStatus string `json:"availabilityStatus"`
	Selected           bool   `json:"selected"`
	CreatedAt          string `json:"createdAt"`
}

type HNWorkbenchSequenceItem struct {
	ID          string `json:"id"`
	SequenceID  string `json:"sequenceId"`
	OrderIndex  int    `json:"orderIndex"`
	ShotID      string `json:"shotId"`
	CandidateID string `json:"candidateId"`
	ResultID    string `json:"resultId"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// HNWorkbenchSnapshot is a strictly read-only, non-secret project-wide view of all
// Shots, Generations, TaskBindings, Archived Results, Candidates, and Main Sequence items.
type HNWorkbenchSnapshot struct {
	ProjectID    string                    `json:"projectId"`
	Exists       bool                      `json:"exists"`
	Shots        []HNWorkbenchShot         `json:"shots"`
	Generations  []HNWorkbenchGeneration   `json:"generations"`
	TaskBindings []HNWorkbenchTaskBinding  `json:"taskBindings"`
	Results      []HNWorkbenchResult       `json:"results"`
	Candidates   []HNWorkbenchCandidate    `json:"candidates"`
	MainSequence []HNWorkbenchSequenceItem `json:"mainSequence"`
	References   []HNWorkbenchReference    `json:"references"`
}

func truncatePromptPreview(prompt string) string {
	runes := []rune(prompt)
	if len(runes) <= 120 {
		return prompt
	}
	return string(runes[:120]) + "…"
}

// GetHNWorkbenchSnapshot loads the full project-level HN state strictly read-only.
// Never creates directories or reconciles in-flight SUBMITTING generations.
func GetHNWorkbenchSnapshot(root, projectID string) (HNWorkbenchSnapshot, error) {
	if !validHNReferenceName(projectID) {
		return HNWorkbenchSnapshot{}, ErrHNProviderPreflight
	}
	empty := HNWorkbenchSnapshot{
		ProjectID:    projectID,
		Exists:       false,
		Shots:        []HNWorkbenchShot{},
		Generations:  []HNWorkbenchGeneration{},
		TaskBindings: []HNWorkbenchTaskBinding{},
		Results:      []HNWorkbenchResult{},
		Candidates:   []HNWorkbenchCandidate{},
		MainSequence: []HNWorkbenchSequenceItem{},
		References:   []HNWorkbenchReference{},
	}

	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return empty, nil
		}
		return HNWorkbenchSnapshot{}, err
	}
	defer w.Close()

	snap := empty
	snap.Exists = true

	selectedByShot := map[string]string{}
	shotRows, err := w.List("shots")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range shotRows {
		var s foundation.Shot
		if json.Unmarshal(raw, &s) != nil || s.ProjectID != projectID {
			continue
		}
		if s.SelectedCandidateID != "" {
			selectedByShot[s.ID] = s.SelectedCandidateID
		}
		snap.Shots = append(snap.Shots, HNWorkbenchShot{
			ID:                  s.ID,
			Label:               s.Label,
			SourceNodeID:        s.SourceNodeID,
			SelectedCandidateID: s.SelectedCandidateID,
			CreatedAt:           s.CreatedAt,
			UpdatedAt:           s.UpdatedAt,
		})
	}

	genRows, err := w.List("generations")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range genRows {
		var g foundation.Generation
		if json.Unmarshal(raw, &g) != nil || g.ProjectID != projectID {
			continue
		}
		snap.Generations = append(snap.Generations, HNWorkbenchGeneration{
			ID:               g.ID,
			NodeID:           g.NodeID,
			ShotID:           g.ShotID,
			PromptPreview:    truncatePromptPreview(g.PromptSnapshot),
			Model:            g.Model,
			ProviderIdentity: g.ProviderIdentity,
			Status:           g.Status,
			SubmissionState:  g.SubmissionState,
			Frozen:           g.Frozen,
			FrozenHash:       g.FrozenHash,
			ReferenceCount:   len(g.ReferenceBindings),
			CreatedAt:        g.CreatedAt,
			UpdatedAt:        g.UpdatedAt,
		})
	}

	bindingRows, err := w.List("task_bindings")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range bindingRows {
		var b foundation.TaskBinding
		if json.Unmarshal(raw, &b) != nil || b.ProjectID != projectID {
			continue
		}
		snap.TaskBindings = append(snap.TaskBindings, HNWorkbenchTaskBinding{
			ID:               b.ID,
			GenerationID:     b.GenerationID,
			ProviderTaskID:   b.ProviderTaskID,
			ProviderIdentity: b.ProviderIdentity,
			BindingState:     b.BindingState,
			LastPolledAt:     b.LastPolledAt,
			ErrorClass:       b.ErrorClass,
			CreatedAt:        b.CreatedAt,
			UpdatedAt:        b.UpdatedAt,
		})
	}

	mimeByJob := map[string]string{}
	jobRows, err := w.List("archive_jobs")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range jobRows {
		var j foundation.ArchiveJob
		if json.Unmarshal(raw, &j) == nil && j.ProjectID == projectID {
			mimeByJob[j.ID] = j.ExpectedMime
		}
	}

	resultRows, err := w.List("results")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range resultRows {
		var r foundation.Result
		if json.Unmarshal(raw, &r) != nil || r.ProjectID != projectID {
			continue
		}
		snap.Results = append(snap.Results, HNWorkbenchResult{
			ID:                   r.ID,
			GenerationID:         r.GenerationID,
			TaskBindingID:        r.TaskBindingID,
			ResultKind:           r.ResultKind,
			Status:               r.Status,
			ArchiveJobID:         r.ArchiveJobID,
			ArchivedRelativePath: r.ArchivedRelativePath,
			SHA256:               r.SHA256,
			ByteLength:           r.ByteLength,
			DurationSeconds:      r.DurationSeconds,
			MimeType:             mimeByJob[r.ArchiveJobID],
			CreatedAt:            r.CreatedAt,
		})
	}

	candRows, err := w.List("candidates")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range candRows {
		var c foundation.Candidate
		if json.Unmarshal(raw, &c) != nil || c.ProjectID != projectID {
			continue
		}
		snap.Candidates = append(snap.Candidates, HNWorkbenchCandidate{
			ID:                 c.ID,
			ShotID:             c.ShotID,
			GenerationID:       c.GenerationID,
			ResultID:           c.ResultID,
			Label:              c.Label,
			AvailabilityStatus: c.AvailabilityStatus,
			Selected:           c.ID != "" && selectedByShot[c.ShotID] == c.ID,
			CreatedAt:          c.CreatedAt,
		})
	}

	seqRows, err := w.List("sequence_items")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range seqRows {
		var item foundation.SequenceItem
		if json.Unmarshal(raw, &item) != nil || item.ProjectID != projectID || item.SequenceID != "main" {
			continue
		}
		snap.MainSequence = append(snap.MainSequence, HNWorkbenchSequenceItem{
			ID:          item.ID,
			SequenceID:  item.SequenceID,
			OrderIndex:  item.OrderIndex,
			ShotID:      item.ShotID,
			CandidateID: item.CandidateID,
			ResultID:    item.ResultID,
			CreatedAt:   item.CreatedAt,
			UpdatedAt:   item.UpdatedAt,
		})
	}

	refRows, err := w.List("reference_versions")
	if err != nil {
		return HNWorkbenchSnapshot{}, err
	}
	for _, raw := range refRows {
		var ref foundation.ReferenceVersion
		if json.Unmarshal(raw, &ref) != nil || ref.ProjectID != projectID {
			continue
		}
		snap.References = append(snap.References, HNWorkbenchReference{
			ID:                 ref.ID,
			LogicalReferenceID: ref.LogicalReferenceID,
			Kind:               ref.Kind,
			MimeType:           ref.MimeType,
			ByteLength:         ref.ByteLength,
			SHA256:             ref.SHA256,
			CreatedAt:          ref.CreatedAt,
		})
	}

	sort.Slice(snap.Shots, func(i, j int) bool {
		if snap.Shots[i].CreatedAt != snap.Shots[j].CreatedAt {
			return snap.Shots[i].CreatedAt > snap.Shots[j].CreatedAt
		}
		return snap.Shots[i].ID < snap.Shots[j].ID
	})
	sort.Slice(snap.Generations, func(i, j int) bool {
		if snap.Generations[i].CreatedAt != snap.Generations[j].CreatedAt {
			return snap.Generations[i].CreatedAt > snap.Generations[j].CreatedAt
		}
		return snap.Generations[i].ID < snap.Generations[j].ID
	})
	sort.Slice(snap.TaskBindings, func(i, j int) bool {
		if snap.TaskBindings[i].CreatedAt != snap.TaskBindings[j].CreatedAt {
			return snap.TaskBindings[i].CreatedAt > snap.TaskBindings[j].CreatedAt
		}
		return snap.TaskBindings[i].ID < snap.TaskBindings[j].ID
	})
	sort.Slice(snap.Results, func(i, j int) bool {
		if snap.Results[i].CreatedAt != snap.Results[j].CreatedAt {
			return snap.Results[i].CreatedAt > snap.Results[j].CreatedAt
		}
		return snap.Results[i].ID < snap.Results[j].ID
	})
	sort.Slice(snap.Candidates, func(i, j int) bool {
		if snap.Candidates[i].CreatedAt != snap.Candidates[j].CreatedAt {
			return snap.Candidates[i].CreatedAt > snap.Candidates[j].CreatedAt
		}
		return snap.Candidates[i].ID < snap.Candidates[j].ID
	})
	sort.Slice(snap.MainSequence, func(i, j int) bool {
		if snap.MainSequence[i].OrderIndex != snap.MainSequence[j].OrderIndex {
			return snap.MainSequence[i].OrderIndex < snap.MainSequence[j].OrderIndex
		}
		return snap.MainSequence[i].ID < snap.MainSequence[j].ID
	})
	sort.Slice(snap.References, func(i, j int) bool {
		if snap.References[i].CreatedAt != snap.References[j].CreatedAt {
			return snap.References[i].CreatedAt > snap.References[j].CreatedAt
		}
		return snap.References[i].ID < snap.References[j].ID
	})

	return snap, nil
}

func isAllowedHNVideoMime(mimeType string) bool {
	return mimeType == "video/mp4" || mimeType == "video/webm"
}

func isAllowedHNImageMime(mimeType string) bool {
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp", "image/x-icon":
		return true
	default:
		return false
	}
}

func openVerifiedHNMediaFile(w *foundation.Workspace, relativePath string, expectedSize int64) (*os.File, int64, time.Time, error) {
	if relativePath == "" || expectedSize <= 0 {
		return nil, 0, time.Time{}, ErrHNProviderNotFound
	}
	path, err := w.Resolve(relativePath)
	if err != nil {
		return nil, 0, time.Time{}, foundation.ErrPlacementIntegrity
	}
	linfo, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, time.Time{}, ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, foundation.ErrPlacementIntegrity
	}
	if !linfo.Mode().IsRegular() || linfo.Size() != expectedSize {
		return nil, 0, time.Time{}, foundation.ErrPlacementIntegrity
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, time.Time{}, ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, foundation.ErrPlacementIntegrity
	}
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() != expectedSize || !os.SameFile(linfo, finfo) {
		f.Close()
		return nil, 0, time.Time{}, foundation.ErrPlacementIntegrity
	}
	return f, finfo.Size(), finfo.ModTime(), nil
}

// OpenHNArchivedResultMedia resolves and opens a verified archived video file strictly read-only.
// Never creates directories or reconciles SUBMITTING generations.
func OpenHNArchivedResultMedia(root, projectID, resultID string) (file *os.File, size int64, modTime time.Time, mimeType string, err error) {
	if !validHNReferenceName(projectID) || !validHNReferenceName(resultID) {
		return nil, 0, time.Time{}, "", ErrHNProviderPreflight
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return nil, 0, time.Time{}, "", ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, "", err
	}
	defer w.Close()

	rawResult, err := w.Read("results", resultID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, time.Time{}, "", ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, "", err
	}
	var res foundation.Result
	if err = json.Unmarshal(rawResult, &res); err != nil {
		return nil, 0, time.Time{}, "", foundation.ErrPlacementIntegrity
	}
	if res.ProjectID != projectID || res.Status != "ARCHIVED" || res.ArchivedRelativePath == "" || res.ArchiveJobID == "" || res.ByteLength <= 0 {
		return nil, 0, time.Time{}, "", ErrHNProviderNotFound
	}

	rawJob, err := w.Read("archive_jobs", res.ArchiveJobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, time.Time{}, "", ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, "", err
	}
	var job foundation.ArchiveJob
	if err = json.Unmarshal(rawJob, &job); err != nil {
		return nil, 0, time.Time{}, "", foundation.ErrPlacementIntegrity
	}
	if job.ProjectID != projectID || job.ResultID != res.ID || !isAllowedHNVideoMime(job.ExpectedMime) {
		return nil, 0, time.Time{}, "", ErrHNProviderNotFound
	}

	f, fsize, fmod, err := openVerifiedHNMediaFile(w, res.ArchivedRelativePath, res.ByteLength)
	if err != nil {
		return nil, 0, time.Time{}, "", err
	}
	return f, fsize, fmod, job.ExpectedMime, nil
}

// OpenHNReferenceImageMedia resolves and opens a frozen image reference file strictly read-only.
// Never creates directories or reconciles SUBMITTING generations.
func OpenHNReferenceImageMedia(root, projectID, referenceID string) (file *os.File, size int64, modTime time.Time, mimeType string, err error) {
	if !validHNReferenceName(projectID) || !validHNReferenceName(referenceID) {
		return nil, 0, time.Time{}, "", ErrHNProviderPreflight
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return nil, 0, time.Time{}, "", ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, "", err
	}
	defer w.Close()

	rawRef, err := w.Read("reference_versions", referenceID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, time.Time{}, "", ErrHNProviderNotFound
		}
		return nil, 0, time.Time{}, "", err
	}
	var ref foundation.ReferenceVersion
	if err = json.Unmarshal(rawRef, &ref); err != nil {
		return nil, 0, time.Time{}, "", foundation.ErrPlacementIntegrity
	}
	if ref.ProjectID != projectID || ref.Kind != "image" || !isAllowedHNImageMime(ref.MimeType) || ref.RelativePath == "" || ref.ByteLength <= 0 {
		return nil, 0, time.Time{}, "", ErrHNProviderNotFound
	}

	f, fsize, fmod, err := openVerifiedHNMediaFile(w, ref.RelativePath, ref.ByteLength)
	if err != nil {
		return nil, 0, time.Time{}, "", err
	}
	return f, fsize, fmod, ref.MimeType, nil
}
