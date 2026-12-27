package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
	"github.com/tigerowo/infinite-canvas/service"
)

func TestHNMediaContentHandlersAndSecurity(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HN_PROJECTS_ROOT", root)
	projectID := "p-media-http"

	mp4 := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x00, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2',
		0x00, 0x00, 0x00, 0x10, 'm', 'd', 'a', 't', '0', '1', '2', '3', '4', '5', '6', '7',
	}
	mp4Sum := sha256.Sum256(mp4)
	gen, err := service.PrepareLocalGeneration(root, projectID, service.HNGenerationPrepareInput{
		NodeID:         "vid-media-1",
		PromptSnapshot: "Media handler test",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: service.HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	arch, err := service.ArchiveLocalResult(root, projectID, gen.GenerationID, "", "video/mp4", bytes.NewReader(mp4), int64(len(mp4)), hex.EncodeToString(mp4Sum[:]))
	if err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}

	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	ref, err := service.SnapshotLocalReference(root, projectID, "ref-http-1", "image/png", bytes.NewReader(png), int64(len(png)))
	if err != nil {
		t.Fatalf("SnapshotLocalReference: %v", err)
	}

	// 1. 200 full video body with security headers.
	reqFull := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content", nil)
	reqFull.RemoteAddr = "127.0.0.1:12345"
	reqFull.Header.Set("X-HN-Local-Request", "1")
	rec := httptest.NewRecorder()
	HNArchivedResultContent(rec, reqFull, projectID, arch.ResultID)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), mp4) {
		t.Fatalf("expected 200 full mp4 body, got %d len=%d", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("Content-Type") != "video/mp4" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Content-Disposition") != "inline" ||
		rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("Last-Modified") != "" {
		t.Fatalf("unexpected video response headers: %v", rec.Header())
	}

	// 2. 206 Range byte slice on video.
	reqRange := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content", nil)
	reqRange.RemoteAddr = "127.0.0.1:12345"
	reqRange.Header.Set("X-HN-Local-Request", "1")
	reqRange.Header.Set("Range", "bytes=4-11")
	rec = httptest.NewRecorder()
	HNArchivedResultContent(rec, reqRange, projectID, arch.ResultID)
	if rec.Code != http.StatusPartialContent || !bytes.Equal(rec.Body.Bytes(), mp4[4:12]) {
		t.Fatalf("expected 206 Range bytes=4-11, got %d body=%q range=%q", rec.Code, rec.Body.Bytes(), rec.Header().Get("Content-Range"))
	}

	// 3. 200 full reference image body.
	reqImg := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/references/"+ref.ID+"/content", nil)
	reqImg.RemoteAddr = "127.0.0.1:12345"
	reqImg.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNReferenceImageContent(rec, reqImg, projectID, ref.ID)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), png) || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected reference image response: code=%d headers=%v", rec.Code, rec.Header())
	}

	// 4. 403 security boundaries: missing header, non-loopback, Authorization, Cookie, query.
	for _, tc := range []struct {
		name string
		req  *http.Request
	}{
		{
			name: "missing-header",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				return r
			}(),
		},
		{
			name: "non-loopback",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content", nil)
				r.RemoteAddr = "198.51.100.7:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				return r
			}(),
		},
		{
			name: "authorization",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				r.Header.Set("Authorization", "Bearer forbidden")
				return r
			}(),
		},
		{
			name: "cookie",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				r.Header.Set("Cookie", "sid=abc")
				return r
			}(),
		},
		{
			name: "query",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+arch.ResultID+"/content?t=1", nil)
				r.RemoteAddr = "127.0.0.1:12345"
				r.Header.Set("X-HN-Local-Request", "1")
				return r
			}(),
		},
	} {
		rec = httptest.NewRecorder()
		HNArchivedResultContent(rec, tc.req, projectID, arch.ResultID)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 5. 404 missing / unarchived result.
	reqMissing := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/missing-res/content", nil)
	reqMissing.RemoteAddr = "127.0.0.1:12345"
	reqMissing.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNArchivedResultContent(rec, reqMissing, projectID, "missing-res")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing result, got %d", rec.Code)
	}

	wMut, err := foundation.OpenExisting(root, projectID, false)
	if err != nil {
		t.Fatalf("OpenExisting rw: %v", err)
	}
	unarch, err := wMut.CreateResult(foundation.Result{GenerationID: gen.GenerationID, ResultKind: "video"})
	wMut.Close()
	if err != nil {
		t.Fatalf("CreateResult unarchived: %v", err)
	}
	reqUnarch := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/results/"+unarch.ID+"/content", nil)
	reqUnarch.RemoteAddr = "127.0.0.1:12345"
	reqUnarch.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNArchivedResultContent(rec, reqUnarch, projectID, unarch.ID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unarchived result, got %d", rec.Code)
	}

	// 6. 400 invalid ID.
	reqBadID := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/bad/results/res/content", nil)
	reqBadID.RemoteAddr = "127.0.0.1:12345"
	reqBadID.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNArchivedResultContent(rec, reqBadID, "../escape", "res")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid projectId, got %d", rec.Code)
	}

	// 7. 503 unset HN_PROJECTS_ROOT.
	t.Setenv("HN_PROJECTS_ROOT", "")
	reqUnset := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/references/"+ref.ID+"/content", nil)
	reqUnset.RemoteAddr = "127.0.0.1:12345"
	reqUnset.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNReferenceImageContent(rec, reqUnset, projectID, ref.ID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when HN_PROJECTS_ROOT unset, got %d", rec.Code)
	}
}
