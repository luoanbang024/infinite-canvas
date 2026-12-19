package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

type stubGoogleTokenSource struct {
	token string
	err   error
	avail bool
}

func (s stubGoogleTokenSource) AccessToken(context.Context) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.token, nil
}
func (s stubGoogleTokenSource) Available() bool  { return s.avail }
func (s stubGoogleTokenSource) AuthMode() string { return "adc" }

func validTestMP4Bytes() []byte {
	return []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x00, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2',
		0x00, 0x00, 0x00, 0x0C, 'm', 'd', 'a', 't', 0xde, 0xad, 0xbe, 0xef,
	}
}

func validTestPNGBytes() []byte {
	return []byte{
		0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xDE,
	}
}

func prepareFrozenGoogleTestGeneration(t *testing.T, root, projectID string, withRef bool, params string) HNPreparedGeneration {
	t.Helper()
	if params == "" {
		params = `{"size":"16:9","videoSeconds":"5","vquality":"720p"}`
	}
	var refs []foundation.ReferenceBinding
	if withRef {
		png := validTestPNGBytes()
		ref, err := SnapshotLocalReference(root, projectID, "ref-img-1", "image/png", bytes.NewReader(png), int64(len(png)))
		if err != nil {
			t.Fatalf("SnapshotLocalReference: %v", err)
		}
		refs = append(refs, foundation.ReferenceBinding{
			ReferenceVersionID: ref.ID,
			SHA256:             ref.SHA256,
			Role:               "firstFrame",
		})
	}
	shot, err := EnsureShotForSourceNode(root, projectID, "video-node-1", "Shot 1")
	if err != nil {
		t.Fatalf("EnsureShotForSourceNode: %v", err)
	}
	gen, err := PrepareLocalGeneration(root, projectID, HNGenerationPrepareInput{
		NodeID:            "video-node-1",
		ShotID:            shot.ShotID,
		PromptSnapshot:    "A calm sunrise over coastal cliffs",
		ProviderIdentity:  HNGoogleInteractionsIdentity,
		Model:             "gemini-omni-1.2-flash",
		Parameters:        json.RawMessage(params),
		ReferenceBindings: refs,
		SourceBaseline:    HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	return gen
}

func TestHNGoogleProviderInlineSubmitPollAndAutoArchive(t *testing.T) {
	root := t.TempDir()
	projectID := "canvas-google-inline-1"
	gen := prepareFrozenGoogleTestGeneration(t, root, projectID, true, "")
	mp4 := validTestMP4Bytes()
	wantSum := sha256.Sum256(mp4)
	wantSHA := hex.EncodeToString(wantSum[:])

	var submitCalls atomic.Int32
	var pollCalls atomic.Int32
	var capturedBody hnGoogleInteractionSubmitBody
	const interactionID = "interaction_inline_001"
	const bearerToken = "ya29.test-short-lived-token-1234567890"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+bearerToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/projects/gen-lang-client-0458009203/locations/global/interactions":
			submitCalls.Add(1)
			if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     interactionID,
				"status": "in_progress",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/projects/gen-lang-client-0458009203/locations/global/interactions/"+interactionID:
			n := pollCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":     interactionID,
					"status": "in_progress",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"interaction": map[string]any{
					"id":     interactionID,
					"status": "completed",
					"output": []map[string]any{
						{
							"type":      "video",
							"delivery":  "inline",
							"mime_type": "video/mp4",
							"data":      base64.StdEncoding.EncodeToString(mp4),
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	provider := &HNGoogleProvider{
		Config: HNGoogleConfig{
			ProjectID:    "gen-lang-client-0458009203",
			Location:     "global",
			DefaultModel: HNGoogleInteractionsDefaultModel,
			DeliveryMode: HNGoogleDeliveryInline,
		},
		TokenSource: stubGoogleTokenSource{token: bearerToken, avail: true},
		baseURL:     srv.URL,
		tlsConfig:   srv.Client().Transport.(*http.Transport).TLSClientConfig,
	}

	if !provider.Status().Configured || provider.Status().DeliveryMode != "inline" {
		t.Fatalf("unexpected provider status: %+v", provider.Status())
	}

	// Nonexistent project must return ErrHNProviderNotFound WITHOUT creating directories on disk.
	if _, err := SubmitHNProviderGeneration(context.Background(), root, "nonexistent-project", "gen-missing", provider); !errors.Is(err, ErrHNProviderNotFound) {
		t.Fatalf("expected ErrHNProviderNotFound for nonexistent project, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "nonexistent-project")); !os.IsNotExist(statErr) {
		t.Fatalf("404 submit must not create project workspace directory on disk")
	}

	// 1. Submit once (with verified reference image attached inline).
	binding, err := SubmitHNProviderGeneration(context.Background(), root, projectID, gen.GenerationID, provider)
	if err != nil {
		t.Fatalf("SubmitHNProviderGeneration: %v", err)
	}
	if binding.ProviderTaskID != interactionID || binding.BindingState != "BOUND" || binding.ProviderIdentity != HNGoogleInteractionsIdentity {
		t.Fatalf("unexpected binding: %+v", binding)
	}
	if submitCalls.Load() != 1 {
		t.Fatalf("expected 1 submit call, got %d", submitCalls.Load())
	}
	if !capturedBody.Background || !capturedBody.Store || len(capturedBody.Input) != 2 || capturedBody.Input[1].Type != "image" || capturedBody.ResponseFormat[0].Delivery != "inline" || capturedBody.ResponseFormat[0].GCSURI != "" {
		t.Fatalf("unexpected submit wire body: %+v", capturedBody)
	}

	// 2. Duplicate submit on same generation must be refused without calling provider again.
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, gen.GenerationID, provider); !errors.Is(err, ErrHNProviderStateConflict) {
		t.Fatalf("expected conflict on duplicate submit, got %v", err)
	}
	if submitCalls.Load() != 1 {
		t.Fatalf("duplicate submit must not hit provider, got %d calls", submitCalls.Load())
	}

	// 3. First poll -> running, no archive yet.
	obs1, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider)
	if err != nil {
		t.Fatalf("first poll: %v", err)
	}
	if obs1.State != "running" || obs1.Terminal || obs1.Archive != nil {
		t.Fatalf("unexpected first poll outcome: %+v", obs1)
	}

	// 4. Second poll -> completed + inline bytes atomically archived into hn/foundation.
	obs2, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider)
	if err != nil {
		t.Fatalf("second poll: %v", err)
	}
	if obs2.State != "succeeded" || !obs2.Terminal || obs2.Archive == nil {
		t.Fatalf("unexpected second poll outcome: %+v", obs2)
	}
	if obs2.Archive.ArchiveStatus != "ARCHIVED" || obs2.Archive.SHA256 != wantSHA || obs2.Archive.ByteLength != int64(len(mp4)) {
		t.Fatalf("unexpected archive facts: %+v", obs2.Archive)
	}

	// Verify archived file exists on disk with exact bytes and SQLite contains zero bearer token bytes.
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		t.Fatalf("OpenExisting: %v", err)
	}
	defer w.Close()
	archivedPath, err := w.Resolve(obs2.Archive.ArchivedRelativePath)
	if err != nil {
		t.Fatalf("Resolve archived path: %v", err)
	}
	diskBytes, err := os.ReadFile(archivedPath)
	if err != nil || !bytes.Equal(diskBytes, mp4) {
		t.Fatalf("archived bytes mismatch: err=%v len=%d", err, len(diskBytes))
	}
	sqliteRaw, err := os.ReadFile(filepath.Join(root, projectID, "metadata", "hn-extension.sqlite"))
	if err != nil || bytes.Contains(sqliteRaw, []byte(bearerToken)) {
		t.Fatalf("SQLite database must never contain bearer token")
	}

	// 5. Third poll -> idempotent fast-path returns existing archive with 0 extra provider HTTP calls.
	obs3, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider)
	if err != nil {
		t.Fatalf("third poll: %v", err)
	}
	if obs3.Archive == nil || obs3.Archive.ResultID != obs2.Archive.ResultID || pollCalls.Load() != 2 {
		t.Fatalf("expected idempotent cached archive with 2 total poll calls, got calls=%d obs=%+v", pollCalls.Load(), obs3)
	}
}

func TestHNGoogleProviderSecurityInvariantsAndConcurrency(t *testing.T) {
	root := t.TempDir()
	projectID := "canvas-google-invariants"
	mp4 := validTestMP4Bytes()
	const bearerToken = "ya29.test-invariants-token-1234567890"

	// A. Preflight failure (bad duration or auth failure) must NOT burn PREPARED -> SUBMISSION_UNKNOWN.
	genBadDur := prepareFrozenGoogleTestGeneration(t, root, projectID, false, `{"size":"16:9","videoSeconds":"999","vquality":"720p"}`)
	provAuthFail := &HNGoogleProvider{
		Config: HNGoogleConfig{
			ProjectID:    "gen-lang-client-0458009203",
			Location:     "global",
			DefaultModel: HNGoogleInteractionsDefaultModel,
			DeliveryMode: HNGoogleDeliveryInline,
		},
		TokenSource: stubGoogleTokenSource{err: ErrHNGoogleAuthFailed, avail: true},
	}
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genBadDur.GenerationID, provAuthFail); !errors.Is(err, ErrHNProviderPreflight) {
		t.Fatalf("expected ErrHNProviderPreflight for bad videoSeconds, got %v", err)
	}
	stBadDur, err := GetHNGenerationExecutionState(root, projectID, genBadDur.GenerationID)
	if err != nil || stBadDur.SubmissionState != "PREPARED" {
		t.Fatalf("bad preflight must preserve PREPARED, got err=%v state=%+v", err, stBadDur)
	}

	genGood := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genGood.GenerationID, provAuthFail); !errors.Is(err, ErrHNGoogleAuthFailed) {
		t.Fatalf("expected ErrHNGoogleAuthFailed before BeginSubmission, got %v", err)
	}
	stAuthFail, err := GetHNGenerationExecutionState(root, projectID, genGood.GenerationID)
	if err != nil || stAuthFail.SubmissionState != "PREPARED" {
		t.Fatalf("ADC auth failure during preflight must preserve PREPARED, got err=%v state=%+v", err, stAuthFail)
	}

	// B. Concurrent double-submit race: exactly 1 succeeds, loser gets ErrHNProviderStateConflict, provider hit once.
	var submitCount atomic.Int32
	var pollCount atomic.Int32
	const raceInteractionID = "interaction_race_001"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			submitCount.Add(1)
			time.Sleep(25 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": raceInteractionID, "status": "queued"})
			return
		}
		pollCount.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": raceInteractionID, "status": "in_progress"})
	}))
	defer srv.Close()

	prov := &HNGoogleProvider{
		Config: HNGoogleConfig{
			ProjectID:    "gen-lang-client-0458009203",
			Location:     "global",
			DefaultModel: HNGoogleInteractionsDefaultModel,
			DeliveryMode: HNGoogleDeliveryInline,
		},
		TokenSource: stubGoogleTokenSource{token: bearerToken, avail: true},
		baseURL:     srv.URL,
		tlsConfig:   srv.Client().Transport.(*http.Transport).TLSClientConfig,
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	bindings := make([]foundation.TaskBinding, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bindings[idx], errs[idx] = SubmitHNProviderGeneration(context.Background(), root, projectID, genGood.GenerationID, prov)
		}(i)
	}
	wg.Wait()

	successes := 0
	conflicts := 0
	var winningBinding foundation.TaskBinding
	for i := 0; i < 2; i++ {
		if errs[i] == nil {
			successes++
			winningBinding = bindings[i]
		} else if errors.Is(errs[i], ErrHNProviderStateConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent submit error[%d]: %v", i, errs[i])
		}
	}
	if successes != 1 || conflicts != 1 || submitCount.Load() != 1 {
		t.Fatalf("expected 1 success + 1 conflict + 1 provider call, got s=%d c=%d calls=%d", successes, conflicts, submitCount.Load())
	}

	// C. Local manual archive (TaskBindingID == "") must NOT hijack provider poll fast-path!
	mp4Sum := sha256.Sum256(mp4)
	if _, err := ArchiveLocalResult(root, projectID, genGood.GenerationID, "", "video/mp4", bytes.NewReader(mp4), int64(len(mp4)), hex.EncodeToString(mp4Sum[:])); err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}
	obsAfterManual, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, winningBinding.ID, prov)
	if err != nil {
		t.Fatalf("PollAndArchiveHNProviderTask after manual local archive: %v", err)
	}
	if obsAfterManual.State != "running" || obsAfterManual.Archive != nil || pollCount.Load() != 1 {
		t.Fatalf("manual local archive must not be returned as provider archive: calls=%d obs=%+v", pollCount.Load(), obsAfterManual)
	}

	// D. Polling winningBinding must NOT reconcile an unrelated in-flight SUBMITTING generation!
	genOther := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	wMut, err := foundation.OpenExisting(root, projectID, false)
	if err != nil {
		t.Fatalf("OpenExisting rw: %v", err)
	}
	if _, _, err := wMut.BeginSubmission(genOther.GenerationID); err != nil {
		wMut.Close()
		t.Fatalf("BeginSubmission other: %v", err)
	}
	wMut.Close()

	if _, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, winningBinding.ID, prov); err != nil {
		t.Fatalf("poll with unrelated SUBMITTING: %v", err)
	}
	stOther, err := GetHNGenerationExecutionState(root, projectID, genOther.GenerationID)
	if err != nil || stOther.SubmissionState != "SUBMITTING" {
		t.Fatalf("polling unrelated task must preserve other generation SUBMITTING, got err=%v state=%+v", err, stOther)
	}
}

func TestHNGoogleProviderURIDeliveryRedirectsAndMediaValidation(t *testing.T) {
	root := t.TempDir()
	projectID := "canvas-google-uri-1"
	gen := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	mp4 := validTestMP4Bytes()
	const interactionID = "interaction_uri_001"
	const bucket = "hn-ai-ic-p0b-output-227314694147"
	const objName = "hn-ai-ic/canvas-google-uri-1/video_01.mp4"
	const bearerToken = "ya29.test-uri-token-1234567890"

	mode := "ok"
	var gcsDownloads atomic.Int32
	var capturedBody hnGoogleInteractionSubmitBody

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+bearerToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/interactions"):
			if mode == "redirect-submit" {
				http.Redirect(w, r, "/elsewhere", http.StatusFound)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&capturedBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "queued"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/interactions/"+interactionID):
			switch mode {
			case "redirect-poll":
				http.Redirect(w, r, "/elsewhere", http.StatusFound)
				return
			case "cross-bucket":
				_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "completed", "outputs": []map[string]any{{"type": "video", "delivery": "uri", "uri": "gs://evil-other-bucket/" + objName}}})
			case "traversal-uri":
				_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "completed", "outputs": []map[string]any{{"type": "video", "delivery": "uri", "uri": "gs://" + bucket + "/a/../b.mp4"}}})
			case "bad-media":
				_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "completed", "outputs": []map[string]any{{"type": "video", "delivery": "inline", "mime_type": "video/mp4", "data": base64.StdEncoding.EncodeToString([]byte("<html>not a video</html>"))}}})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "completed", "outputs": []map[string]any{{"type": "video", "delivery": "uri", "uri": "gs://" + bucket + "/" + objName}}})
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/gcs/"+bucket+"/o/"):
			gcsDownloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	provider := &HNGoogleProvider{
		Config: HNGoogleConfig{
			ProjectID:    "gen-lang-client-0458009203",
			Location:     "global",
			DefaultModel: HNGoogleInteractionsDefaultModel,
			DeliveryMode: HNGoogleDeliveryURI,
			OutputBucket: bucket,
		},
		TokenSource: stubGoogleTokenSource{token: bearerToken, avail: true},
		baseURL:     srv.URL,
		gcsBaseURL:  srv.URL + "/gcs",
		tlsConfig:   srv.Client().Transport.(*http.Transport).TLSClientConfig,
	}

	binding, err := SubmitHNProviderGeneration(context.Background(), root, projectID, gen.GenerationID, provider)
	if err != nil {
		t.Fatalf("submit uri mode: %v", err)
	}
	if capturedBody.ResponseFormat[0].Delivery != "uri" || !strings.HasPrefix(capturedBody.ResponseFormat[0].GCSURI, "gs://"+bucket+"/hn-ai-ic/") {
		t.Fatalf("unexpected uri submit format: %+v", capturedBody.ResponseFormat)
	}

	// Negative tests: redirect, cross-bucket, traversal URI, non-video payload all rejected with 0 downloads.
	for _, tc := range []struct {
		name    string
		wantErr error
	}{
		{"redirect-poll", ErrHNProviderProtocol},
		{"cross-bucket", ErrHNProviderMedia},
		{"traversal-uri", ErrHNProviderMedia},
		{"bad-media", ErrHNProviderMedia},
	} {
		mode = tc.name
		if _, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider); !errors.Is(err, tc.wantErr) {
			t.Fatalf("case %s: expected %v, got %v", tc.name, tc.wantErr, err)
		}
	}
	if gcsDownloads.Load() != 0 {
		t.Fatalf("rejected cases must not trigger GCS download, got %d", gcsDownloads.Load())
	}

	// Reject GCS URI when configured in inline mode.
	inlineProv := *provider
	inlineProv.Config.DeliveryMode = HNGoogleDeliveryInline
	mode = "ok"
	if _, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, &inlineProv); !errors.Is(err, ErrHNProviderMedia) {
		t.Fatalf("inline mode must reject GCS URI download, got %v", err)
	}

	// Bound bucket URI succeeds and archives atomically.
	mode = "ok"
	obs, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider)
	if err != nil {
		t.Fatalf("poll uri mode: %v", err)
	}
	if obs.Archive == nil || obs.Archive.ArchiveStatus != "ARCHIVED" || gcsDownloads.Load() != 1 {
		t.Fatalf("unexpected uri archive result: calls=%d obs=%+v", gcsDownloads.Load(), obs)
	}

	// Redirect on Submit is rejected without following.
	genRedir := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	mode = "redirect-submit"
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genRedir.GenerationID, provider); !errors.Is(err, ErrHNSubmissionUnknown) {
		t.Fatalf("expected ErrHNSubmissionUnknown on redirect submit, got %v", err)
	}
}

func TestHNGoogleProviderTerminalFailureAndSubmitUnknown(t *testing.T) {
	root := t.TempDir()
	projectID := "canvas-google-fail-1"
	genFail := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	const interactionID = "interaction_fail_001"
	const bearerToken = "ya29.test-fail-token-1234567890"

	failSubmit := false
	var pollCalls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if failSubmit {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "queued"})
			return
		}
		pollCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": interactionID, "status": "failed"})
	}))
	defer srv.Close()

	provider := &HNGoogleProvider{
		Config: HNGoogleConfig{
			ProjectID:    "gen-lang-client-0458009203",
			Location:     "global",
			DefaultModel: HNGoogleInteractionsDefaultModel,
			DeliveryMode: HNGoogleDeliveryInline,
		},
		TokenSource: stubGoogleTokenSource{token: bearerToken, avail: true},
		baseURL:     srv.URL,
		tlsConfig:   srv.Client().Transport.(*http.Transport).TLSClientConfig,
	}

	binding, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genFail.GenerationID, provider)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	obs, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider)
	if err != nil {
		t.Fatalf("poll failed state: %v", err)
	}
	if obs.State != "failed" || !obs.Terminal || obs.SafeFailureClass != "GOOGLE_INTERACTION_FAILED" || obs.Archive != nil {
		t.Fatalf("unexpected failed observation: %+v", obs)
	}
	// Repeat poll on persisted terminal failure does not re-hit provider.
	obs2, err := PollAndArchiveHNProviderTask(context.Background(), root, projectID, binding.ID, provider)
	if err != nil || obs2.SafeFailureClass != "GOOGLE_INTERACTION_FAILED" || pollCalls.Load() != 1 {
		t.Fatalf("expected cached terminal failure with 1 poll call, got calls=%d err=%v obs=%+v", pollCalls.Load(), err, obs2)
	}

	// Submit 500 failure transitions generation to SUBMISSION_UNKNOWN and blocks retry.
	genUnknown := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	failSubmit = true
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genUnknown.GenerationID, provider); !errors.Is(err, ErrHNSubmissionUnknown) {
		t.Fatalf("expected ErrHNSubmissionUnknown on 500 submit, got %v", err)
	}
	st, err := GetHNGenerationExecutionState(root, projectID, genUnknown.GenerationID)
	if err != nil || st.SubmissionState != "SUBMISSION_UNKNOWN" {
		t.Fatalf("expected SUBMISSION_UNKNOWN persisted, got err=%v state=%+v", err, st)
	}
}

func TestHNGoogleProviderSubmitAcceptsLargeInline200Response(t *testing.T) {
	root := t.TempDir()
	projectID := "canvas-google-inline-sync-1"
	gen := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	const interactionID = "interaction_sync_inline_001"
	const bearerToken = "ya29.test-sync-token-1234567890"
	largeInlinePayload := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("A"), 80<<10)) // > 64 KiB

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     interactionID,
			"status": "completed",
			"outputs": []map[string]any{
				{
					"type":      "video",
					"delivery":  "inline",
					"mime_type": "video/mp4",
					"data":      largeInlinePayload,
				},
			},
		})
	}))
	defer srv.Close()

	provider := &HNGoogleProvider{
		Config: HNGoogleConfig{
			ProjectID:    "gen-lang-client-0458009203",
			Location:     "global",
			DefaultModel: HNGoogleInteractionsDefaultModel,
			DeliveryMode: HNGoogleDeliveryInline,
		},
		TokenSource: stubGoogleTokenSource{token: bearerToken, avail: true},
		baseURL:     srv.URL,
		tlsConfig:   srv.Client().Transport.(*http.Transport).TLSClientConfig,
	}

	binding, err := SubmitHNProviderGeneration(context.Background(), root, projectID, gen.GenerationID, provider)
	if err != nil {
		t.Fatalf("expected large inline 200 submit response to succeed, got %v", err)
	}
	if binding.ProviderTaskID != interactionID {
		t.Fatalf("expected interaction ID %q, got %q", interactionID, binding.ProviderTaskID)
	}

	// Non-2xx inline response > 64 KiB stays capped (ErrHNProviderProtocol -> ErrHNSubmissionUnknown).
	genErrCap := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	errCapSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write(bytes.Repeat([]byte("X"), 70<<10))
	}))
	defer errCapSrv.Close()
	errProv := *provider
	errProv.baseURL = errCapSrv.URL
	errProv.tlsConfig = errCapSrv.Client().Transport.(*http.Transport).TLSClientConfig
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genErrCap.GenerationID, &errProv); !errors.Is(err, ErrHNSubmissionUnknown) {
		t.Fatalf("expected ErrHNSubmissionUnknown for oversized 500 inline response, got %v", err)
	}
	if errProv.LastSafeDiagnostic != "response_read_or_size_limit" {
		t.Fatalf("expected response_read_or_size_limit diagnostic, got %q", errProv.LastSafeDiagnostic)
	}

	// 200 OK in URI mode stays capped at 64 KiB.
	genURICap := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	uriProv := *provider
	uriProv.Config.DeliveryMode = HNGoogleDeliveryURI
	uriProv.Config.OutputBucket = "hn-ai-ic-p0b-output-22734694147"
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genURICap.GenerationID, &uriProv); !errors.Is(err, ErrHNSubmissionUnknown) {
		t.Fatalf("expected ErrHNSubmissionUnknown for oversized 200 URI response, got %v", err)
	}
	if uriProv.LastSafeDiagnostic != "response_read_or_size_limit" {
		t.Fatalf("expected response_read_or_size_limit for oversized URI response, got %q", uriProv.LastSafeDiagnostic)
	}

	// Explicit p.timeout overrides 180s/90s defaults.
	genTimeout := prepareFrozenGoogleTestGeneration(t, root, projectID, false, "")
	slowSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer slowSrv.Close()
	timeoutProv := *provider
	timeoutProv.baseURL = slowSrv.URL
	timeoutProv.tlsConfig = slowSrv.Client().Transport.(*http.Transport).TLSClientConfig
	timeoutProv.timeout = 80 * time.Millisecond
	started := time.Now()
	if _, err := SubmitHNProviderGeneration(context.Background(), root, projectID, genTimeout.GenerationID, &timeoutProv); !errors.Is(err, ErrHNSubmissionUnknown) {
		t.Fatalf("expected timeout -> ErrHNSubmissionUnknown, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("expected p.timeout (80ms) to override 180s default, elapsed=%v", elapsed)
	}
}
