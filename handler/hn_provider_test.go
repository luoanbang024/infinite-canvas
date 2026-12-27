package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
	"github.com/tigerowo/infinite-canvas/service"
)

type fakeHandlerVideoProvider struct {
	configured   bool
	pollCalls    int
	mp4          []byte
	preflightErr error
	pollErr      error
}

func (f *fakeHandlerVideoProvider) Identity() string { return service.HNGoogleInteractionsIdentity }
func (f *fakeHandlerVideoProvider) Status() service.HNVideoProviderStatus {
	return service.HNVideoProviderStatus{
		ProviderIdentity: service.HNGoogleInteractionsIdentity,
		Configured:       f.configured,
		AuthMode:         "adc",
		DefaultModel:     service.HNGoogleInteractionsDefaultModel,
		DeliveryMode:     service.HNGoogleDeliveryInline,
		ProjectBound:     f.configured,
		BucketBound:      false,
	}
}
func (f *fakeHandlerVideoProvider) PreflightSubmit(_ context.Context, _ service.HNVideoSubmitRequest) error {
	return f.preflightErr
}
func (f *fakeHandlerVideoProvider) Submit(_ context.Context, _ service.HNVideoSubmitRequest) (service.SubmissionAcceptance, error) {
	return service.SubmissionAcceptance{ProviderTaskID: "interaction_http_001"}, nil
}
func (f *fakeHandlerVideoProvider) Poll(_ context.Context, _ foundation.TaskBinding) (service.HNVideoPollResult, error) {
	f.pollCalls++
	if f.pollErr != nil {
		return service.HNVideoPollResult{}, f.pollErr
	}
	if f.pollCalls == 1 {
		return service.HNVideoPollResult{State: "running"}, nil
	}
	return service.HNVideoPollResult{
		State:       "succeeded",
		Terminal:    true,
		InlineVideo: f.mp4,
		InlineMime:  "video/mp4",
	}, nil
}
func (f *fakeHandlerVideoProvider) FetchMedia(_ context.Context, _ foundation.TaskBinding, _ string) (io.ReadCloser, int64, string, error) {
	return nil, 0, "", service.ErrHNProviderMedia
}

func TestHNProviderHandlersEndToEndAndSecurityBoundaries(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HN_PROJECTS_ROOT", root)
	mp4 := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x00, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2',
	}
	fake := &fakeHandlerVideoProvider{configured: true, mp4: mp4}
	restore := setHNVideoProviderFactory(func() service.HNVideoProvider { return fake })
	t.Cleanup(restore)

	// 1. Security boundaries: non-loopback, missing header, Authorization/Cookie/query rejected, OPTIONS validated.
	reqForeign := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	reqForeign.RemoteAddr = "198.51.100.10:12345"
	reqForeign.Header.Set("X-HN-Local-Request", "1")
	rec := httptest.NewRecorder()
	HNProviderStatus(rec, reqForeign)
	if rec.Code != http.StatusForbidden || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 403 + no-store for non-loopback, got %d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	reqNoHeader := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	reqNoHeader.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	HNProviderStatus(rec, reqNoHeader)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing header, got %d", rec.Code)
	}

	reqAuthHeader := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	reqAuthHeader.RemoteAddr = "127.0.0.1:12345"
	reqAuthHeader.Header.Set("X-HN-Local-Request", "1")
	reqAuthHeader.Header.Set("Authorization", "Bearer forbidden")
	rec = httptest.NewRecorder()
	HNProviderStatus(rec, reqAuthHeader)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Authorization header, got %d", rec.Code)
	}

	reqQuery := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/providers/status?foo=1", nil)
	reqQuery.RemoteAddr = "127.0.0.1:12345"
	reqQuery.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNProviderStatus(rec, reqQuery)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unexpected query string, got %d", rec.Code)
	}

	// OPTIONS CORS preflight checks (GET omits Content-Type; unauthorized header rejected).
	optGood := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	optGood.RemoteAddr = "127.0.0.1:12345"
	optGood.Header.Set("Origin", "http://127.0.0.1:3000")
	optGood.Header.Set("Access-Control-Request-Method", http.MethodGet)
	optGood.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request")
	rec = httptest.NewRecorder()
	HNProviderOptions(rec, optGood, true)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Headers") != "X-HN-Local-Request, Range" {
		t.Fatalf("unexpected GET OPTIONS response: code=%d headers=%v", rec.Code, rec.Header())
	}

	optBadHdr := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	optBadHdr.RemoteAddr = "127.0.0.1:12345"
	optBadHdr.Header.Set("Origin", "http://127.0.0.1:3000")
	optBadHdr.Header.Set("Access-Control-Request-Method", http.MethodGet)
	optBadHdr.Header.Set("Access-Control-Request-Headers", "Authorization")
	rec = httptest.NewRecorder()
	HNProviderOptions(rec, optBadHdr, true)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthorized preflight header, got %d", rec.Code)
	}

	// 2. Provider status returns non-secret readiness facts.
	reqStatus := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	reqStatus.RemoteAddr = "127.0.0.1:12345"
	reqStatus.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNProviderStatus(rec, reqStatus)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"configured":true`) || strings.Contains(strings.ToLower(rec.Body.String()), "token") {
		t.Fatalf("unexpected status response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Submit negative cases: bad Content-Type, unknown JSON field, mismatched providerIdentity, unconfigured 503.
	projectID := "canvas-http-e2e"
	prep, err := service.PrepareLocalGeneration(root, projectID, service.HNGenerationPrepareInput{
		NodeID:         "vid-1",
		PromptSnapshot: "Ocean waves at golden hour",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: service.HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}

	badCT := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/generations/"+prep.GenerationID+"/submit", bytes.NewBufferString(`{}`))
	badCT.RemoteAddr = "127.0.0.1:12345"
	badCT.Header.Set("Content-Type", "text/plain")
	badCT.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNSubmitGeneration(rec, badCT, projectID, prep.GenerationID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for text/plain, got %d", rec.Code)
	}

	badField := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/generations/"+prep.GenerationID+"/submit", bytes.NewBufferString(`{"unknown":true}`))
	badField.RemoteAddr = "127.0.0.1:12345"
	badField.Header.Set("Content-Type", "application/json")
	badField.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNSubmitGeneration(rec, badField, projectID, prep.GenerationID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown JSON field, got %d", rec.Code)
	}

	badProvider := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/generations/"+prep.GenerationID+"/submit", bytes.NewBufferString(`{"providerIdentity":"other-provider"}`))
	badProvider.RemoteAddr = "127.0.0.1:12345"
	badProvider.Header.Set("Content-Type", "application/json")
	badProvider.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNSubmitGeneration(rec, badProvider, projectID, prep.GenerationID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatched providerIdentity, got %d", rec.Code)
	}

	// 4. Valid Submit -> Duplicate Submit 409 -> Poll with non-empty body 400 -> Poll (running) -> Poll (succeeded + archived) -> Execution GET.
	submitReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/generations/"+prep.GenerationID+"/submit", bytes.NewBufferString(`{"providerIdentity":"`+service.HNGoogleInteractionsIdentity+`"}`))
	submitReq.RemoteAddr = "127.0.0.1:12345"
	submitReq.Header.Set("Content-Type", "application/json")
	submitReq.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNSubmitGeneration(rec, submitReq, projectID, prep.GenerationID)
	if rec.Code != http.StatusOK {
		t.Fatalf("submit failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var submitResp struct {
		Code int                    `json:"code"`
		Data foundation.TaskBinding `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &submitResp); err != nil || submitResp.Code != 0 || submitResp.Data.ID == "" {
		t.Fatalf("unexpected submit response: %s", rec.Body.String())
	}
	bindingID := submitResp.Data.ID

	dupReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/generations/"+prep.GenerationID+"/submit", bytes.NewBufferString(`{"providerIdentity":"`+service.HNGoogleInteractionsIdentity+`"}`))
	dupReq.RemoteAddr = "127.0.0.1:12345"
	dupReq.Header.Set("Content-Type", "application/json")
	dupReq.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNSubmitGeneration(rec, dupReq, projectID, prep.GenerationID)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate submit, got %d body=%s", rec.Code, rec.Body.String())
	}

	pollNonEmpty := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/task-bindings/"+bindingID+"/poll-archive", bytes.NewBufferString(`{"extra":1}`))
	pollNonEmpty.RemoteAddr = "127.0.0.1:12345"
	pollNonEmpty.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNPollAndArchiveTask(rec, pollNonEmpty, projectID, bindingID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on non-empty poll-archive body, got %d", rec.Code)
	}

	pollReq1 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/task-bindings/"+bindingID+"/poll-archive", nil)
	pollReq1.RemoteAddr = "127.0.0.1:12345"
	pollReq1.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNPollAndArchiveTask(rec, pollReq1, projectID, bindingID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"running"`) {
		t.Fatalf("unexpected first poll response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	pollReq2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/task-bindings/"+bindingID+"/poll-archive", nil)
	pollReq2.RemoteAddr = "127.0.0.1:12345"
	pollReq2.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNPollAndArchiveTask(rec, pollReq2, projectID, bindingID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"archiveStatus":"ARCHIVED"`) {
		t.Fatalf("unexpected second poll response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	execReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/generations/"+prep.GenerationID+"/execution", nil)
	execReq.RemoteAddr = "127.0.0.1:12345"
	execReq.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNGenerationExecution(rec, execReq, projectID, prep.GenerationID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"submissionState":"SUBMITTED"`) || !strings.Contains(rec.Body.String(), `"archiveStatus":"ARCHIVED"`) {
		t.Fatalf("unexpected execution state response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unconfigured provider returns 503.
	fake.configured = false
	unconfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/task-bindings/"+bindingID+"/poll-archive", nil)
	unconfReq.RemoteAddr = "127.0.0.1:12345"
	unconfReq.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNPollAndArchiveTask(rec, unconfReq, projectID, bindingID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when provider unconfigured, got %d", rec.Code)
	}
}
