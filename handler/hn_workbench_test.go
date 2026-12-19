package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tigerowo/infinite-canvas/service"
)

func TestHNWorkbenchSnapshotHandler(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HN_PROJECTS_ROOT", root)

	// Missing X-HN-Local-Request header -> 403.
	reqNoHdr := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench", nil)
	reqNoHdr.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqNoHdr, "p1")
	if rec.Code != http.StatusForbidden || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 403 + no-store, got %d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// Nonexistent project returns 200 with exists=false.
	reqEmpty := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p-empty/workbench", nil)
	reqEmpty.RemoteAddr = "127.0.0.1:12345"
	reqEmpty.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqEmpty, "p-empty")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"exists":false`) {
		t.Fatalf("expected 200 exists=false, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Populated project returns shots & generations.
	projectID := "p-workbench-http"
	if _, err := service.PrepareLocalGeneration(root, projectID, service.HNGenerationPrepareInput{
		NodeID:         "vid-1",
		PromptSnapshot: "Night city rain",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: service.HNGenerationSourceBaseline,
	}); err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	reqPop := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/workbench", nil)
	reqPop.RemoteAddr = "127.0.0.1:12345"
	reqPop.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqPop, projectID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"exists":true`) || !strings.Contains(rec.Body.String(), "Night city rain") {
		t.Fatalf("expected populated workbench snapshot, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Non-loopback RemoteAddr -> 403.
	reqRemote := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench", nil)
	reqRemote.RemoteAddr = "10.0.0.5:12345"
	reqRemote.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqRemote, "p1")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback, got %d", rec.Code)
	}

	// Authorization / Cookie / query / non-empty body rejected.
	for _, tc := range []struct {
		name   string
		req    *http.Request
		expect int
	}{
		{
			name: "authorization",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				r.Header.Set("Authorization", "Bearer secret")
				return r
			}(),
			expect: http.StatusForbidden,
		},
		{
			name: "cookie",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				r.Header.Set("Cookie", "sid=abc")
				return r
			}(),
			expect: http.StatusForbidden,
		},
		{
			name: "query",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench?debug=1", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				return r
			}(),
			expect: http.StatusForbidden,
		},
		{
			name: "non-empty-body",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench", strings.NewReader(`{}`))
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				return r
			}(),
			expect: http.StatusBadRequest,
		},
	} {
		rec = httptest.NewRecorder()
		HNWorkbenchSnapshot(rec, tc.req, "p1")
		if rec.Code != tc.expect {
			t.Fatalf("%s: expected %d, got %d body=%s", tc.name, tc.expect, rec.Code, rec.Body.String())
		}
	}

	// Invalid project ID -> 400.
	reqBadID := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/bad/workbench", nil)
	reqBadID.RemoteAddr = "127.0.0.1:12345"
	reqBadID.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqBadID, "../escape")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid projectId, got %d", rec.Code)
	}

	// Corrupted SQLite -> 500.
	corruptProj := "p-corrupt-http"
	corruptMeta := filepath.Join(root, corruptProj, "metadata")
	if err := os.MkdirAll(corruptMeta, 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptMeta, "hn-extension.sqlite"), []byte("corrupt"), 0600); err != nil {
		t.Fatalf("write: %v", err)
	}
	reqCorrupt := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+corruptProj+"/workbench", nil)
	reqCorrupt.RemoteAddr = "127.0.0.1:12345"
	reqCorrupt.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqCorrupt, corruptProj)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 for corrupt sqlite, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Unset HN_PROJECTS_ROOT -> 503.
	t.Setenv("HN_PROJECTS_ROOT", "")
	reqUnset := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/p1/workbench", nil)
	reqUnset.RemoteAddr = "127.0.0.1:12345"
	reqUnset.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNWorkbenchSnapshot(rec, reqUnset, "p1")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when HN_PROJECTS_ROOT unset, got %d", rec.Code)
	}
}
