package router

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/tigerowo/infinite-canvas/service"
)

func TestHNProviderRoutesLogSuppressionAndCORS(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var logBuf bytes.Buffer
	prevOut := gin.DefaultWriter
	gin.DefaultWriter = &logBuf
	t.Cleanup(func() { gin.DefaultWriter = prevOut })

	r := New()

	// 1. OPTIONS preflight on read-only status route succeeds cleanly without Gin request log.
	opt := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	opt.RemoteAddr = "127.0.0.1:12345"
	opt.Header.Set("Origin", "http://127.0.0.1:3000")
	opt.Header.Set("Access-Control-Request-Method", http.MethodGet)
	opt.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, opt)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for status OPTIONS, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. GET /api/hn/providers/status returns 200 with Cache-Control: no-store and zero Gin access log.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/providers/status", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 200 + no-store, got %d cc=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	if strings.Contains(logBuf.String(), "/api/hn/providers/status") {
		t.Fatalf("provider route must suppress Gin default logger, got log: %s", logBuf.String())
	}

	// 3. OPTIONS preflight on /api/hn/projects/:projectId/workbench (valid GET -> 204, unauthorized header/method -> 403).
	t.Setenv("HN_PROJECTS_ROOT", t.TempDir())
	wbOptOK := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/projects/proj-wb-1/workbench", nil)
	wbOptOK.RemoteAddr = "127.0.0.1:12345"
	wbOptOK.Header.Set("Origin", "http://127.0.0.1:3000")
	wbOptOK.Header.Set("Access-Control-Request-Method", http.MethodGet)
	wbOptOK.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, wbOptOK)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 204 + no-store for workbench OPTIONS, got %d cc=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}

	wbOptBadMethod := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/projects/proj-wb-1/workbench", nil)
	wbOptBadMethod.RemoteAddr = "127.0.0.1:12345"
	wbOptBadMethod.Header.Set("Origin", "http://127.0.0.1:3000")
	wbOptBadMethod.Header.Set("Access-Control-Request-Method", http.MethodPost)
	wbOptBadMethod.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, wbOptBadMethod)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for workbench OPTIONS POST, got %d", rec.Code)
	}

	wbOptBadHdr := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/projects/proj-wb-1/workbench", nil)
	wbOptBadHdr.RemoteAddr = "127.0.0.1:12345"
	wbOptBadHdr.Header.Set("Origin", "http://127.0.0.1:3000")
	wbOptBadHdr.Header.Set("Access-Control-Request-Method", http.MethodGet)
	wbOptBadHdr.Header.Set("Access-Control-Request-Headers", "Authorization")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, wbOptBadHdr)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for workbench OPTIONS Authorization header, got %d", rec.Code)
	}

	// 4. GET /api/hn/projects/:projectId/workbench returns 200 + Cache-Control: no-store and suppresses Gin log.
	wbGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/proj-wb-1/workbench", nil)
	wbGet.RemoteAddr = "127.0.0.1:12345"
	wbGet.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, wbGet)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"projectId":"proj-wb-1"`) {
		t.Fatalf("expected 200 + no-store + projectId for workbench GET, got %d cc=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	if strings.Contains(logBuf.String(), "/workbench") {
		t.Fatalf("workbench route must suppress Gin default logger, got log: %s", logBuf.String())
	}

	// 5. Media content routes: OPTIONS CORS allows Range header, GET returns 200, zero Gin access log.
	mediaRoot := t.TempDir()
	t.Setenv("HN_PROJECTS_ROOT", mediaRoot)
	mediaProj := "proj-media-router"
	gen, err := service.PrepareLocalGeneration(mediaRoot, mediaProj, service.HNGenerationPrepareInput{
		NodeID:         "vid-r-1",
		PromptSnapshot: "Router media test",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: service.HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	mp4 := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x00, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2',
	}
	mp4Sum := sha256.Sum256(mp4)
	arch, err := service.ArchiveLocalResult(mediaRoot, mediaProj, gen.GenerationID, "", "video/mp4", bytes.NewReader(mp4), int64(len(mp4)), hex.EncodeToString(mp4Sum[:]))
	if err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	ref, err := service.SnapshotLocalReference(mediaRoot, mediaProj, "ref-r-1", "image/png", bytes.NewReader(png), int64(len(png)))
	if err != nil {
		t.Fatalf("SnapshotLocalReference: %v", err)
	}

	for _, path := range []string{
		"/api/hn/projects/" + mediaProj + "/results/" + arch.ResultID + "/content",
		"/api/hn/projects/" + mediaProj + "/references/" + ref.ID + "/content",
	} {
		mOpt := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080"+path, nil)
		mOpt.RemoteAddr = "127.0.0.1:12345"
		mOpt.Header.Set("Origin", "http://127.0.0.1:3000")
		mOpt.Header.Set("Access-Control-Request-Method", http.MethodGet)
		mOpt.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request, Range")
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, mOpt)
		if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Headers") != "X-HN-Local-Request, Range" {
			t.Fatalf("expected 204 + allow Range for OPTIONS %s, got %d headers=%v", path, rec.Code, rec.Header())
		}

		mGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+path, nil)
		mGet.RemoteAddr = "127.0.0.1:12345"
		mGet.Header.Set("X-HN-Local-Request", "1")
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, mGet)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("expected 200 + no-store + nosniff for GET %s, got %d headers=%v", path, rec.Code, rec.Header())
		}
	}
	if strings.Contains(logBuf.String(), "/content") {
		t.Fatalf("media content routes must suppress Gin default logger, got log: %s", logBuf.String())
	}

	// 6. Handoff routes: OPTIONS CORS (GET/POST/Range) + GET list + POST empty 409 + zero Gin access log.
	hoOptGet := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs", nil)
	hoOptGet.RemoteAddr = "127.0.0.1:12345"
	hoOptGet.Header.Set("Origin", "http://127.0.0.1:3000")
	hoOptGet.Header.Set("Access-Control-Request-Method", http.MethodGet)
	hoOptGet.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, hoOptGet)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected 204 for handoffs OPTIONS GET, got %d headers=%v", rec.Code, rec.Header())
	}

	hoOptPost := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs/jianying-draft", nil)
	hoOptPost.RemoteAddr = "127.0.0.1:12345"
	hoOptPost.Header.Set("Origin", "http://127.0.0.1:3000")
	hoOptPost.Header.Set("Access-Control-Request-Method", http.MethodPost)
	hoOptPost.Header.Set("Access-Control-Request-Headers", "Content-Type, X-HN-Local-Request")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, hoOptPost)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Methods") != http.MethodPost {
		t.Fatalf("expected 204 for jianying-draft OPTIONS POST, got %d headers=%v", rec.Code, rec.Header())
	}

	hoOptRC := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs/h-1/rough-cut", nil)
	hoOptRC.RemoteAddr = "127.0.0.1:12345"
	hoOptRC.Header.Set("Origin", "http://127.0.0.1:3000")
	hoOptRC.Header.Set("Access-Control-Request-Method", http.MethodGet)
	hoOptRC.Header.Set("Access-Control-Request-Headers", "X-HN-Local-Request, Range")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, hoOptRC)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Headers") != "X-HN-Local-Request, Range" {
		t.Fatalf("expected 204 + allow Range for rough-cut OPTIONS GET, got %d headers=%v", rec.Code, rec.Header())
	}

	hoList := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs", nil)
	hoList.RemoteAddr = "127.0.0.1:12345"
	hoList.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, hoList)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"handoffs":[]`) {
		t.Fatalf("expected 200 empty handoffs, got %d body=%s", rec.Code, rec.Body.String())
	}

	hoCreate := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs/jianying-draft", strings.NewReader(`{}`))
	hoCreate.RemoteAddr = "127.0.0.1:12345"
	hoCreate.Header.Set("X-HN-Local-Request", "1")
	hoCreate.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, hoCreate)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for empty sequence jianying-draft, got %d body=%s", rec.Code, rec.Body.String())
	}

	hoRC := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs/missing/rough-cut", nil)
	hoRC.RemoteAddr = "127.0.0.1:12345"
	hoRC.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, hoRC)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing rough-cut, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 7. New FCPXML, subtitles, and audio-assets routes: CORS preflight + 200/404 + zero Gin log.
	for _, tc := range []struct {
		method string
		path   string
		reqHdr string
	}{
		{http.MethodGet, "/api/hn/projects/" + mediaProj + "/handoffs/h-1/fcpxml", "X-HN-Local-Request"},
		{http.MethodGet, "/api/hn/projects/" + mediaProj + "/handoffs/h-1/subtitles", "X-HN-Local-Request"},
		{http.MethodGet, "/api/hn/projects/" + mediaProj + "/handoffs/audio-assets", "X-HN-Local-Request"},
		{http.MethodPost, "/api/hn/projects/" + mediaProj + "/handoffs/audio-assets", "Content-Type, X-HN-Local-Request"},
		{http.MethodGet, "/api/hn/projects/" + mediaProj + "/handoffs/audio-assets/a-1/content", "X-HN-Local-Request, Range"},
		{http.MethodDelete, "/api/hn/projects/" + mediaProj + "/handoffs/audio-assets/a-1", "X-HN-Local-Request"},
	} {
		opt := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080"+tc.path, nil)
		opt.RemoteAddr = "127.0.0.1:12345"
		opt.Header.Set("Origin", "http://127.0.0.1:3000")
		opt.Header.Set("Access-Control-Request-Method", tc.method)
		opt.Header.Set("Access-Control-Request-Headers", tc.reqHdr)
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, opt)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 for OPTIONS %s (%s), got %d body=%s", tc.path, tc.method, rec.Code, rec.Body.String())
		}
	}

	audList := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs/audio-assets", nil)
	audList.RemoteAddr = "127.0.0.1:12345"
	audList.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, audList)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"assets":[]`) {
		t.Fatalf("expected 200 empty audio assets, got %d body=%s", rec.Code, rec.Body.String())
	}

	fcpxml404 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/handoffs/missing/fcpxml", nil)
	fcpxml404.RemoteAddr = "127.0.0.1:12345"
	fcpxml404.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, fcpxml404)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing fcpxml, got %d body=%s", rec.Code, rec.Body.String())
	}

	if strings.Contains(logBuf.String(), "/handoffs") {
		t.Fatalf("handoff routes must suppress Gin default logger, got log: %s", logBuf.String())
	}

	// 8. Storyboard routes: OPTIONS preflight + GET status + zero Gin access log.
	for _, tc := range []struct {
		method string
		path   string
		reqHdr string
	}{
		{http.MethodGet, "/api/hn/projects/" + mediaProj + "/storyboard/status", "X-HN-Local-Request"},
		{http.MethodPost, "/api/hn/projects/" + mediaProj + "/storyboard/breakdown", "Content-Type, X-HN-Local-Request"},
		{http.MethodPost, "/api/hn/projects/" + mediaProj + "/storyboard/import", "Content-Type, X-HN-Local-Request"},
		{http.MethodPost, "/api/hn/projects/" + mediaProj + "/storyboard/apply", "Content-Type, X-HN-Local-Request"},
	} {
		opt := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080"+tc.path, nil)
		opt.RemoteAddr = "127.0.0.1:12345"
		opt.Header.Set("Origin", "http://127.0.0.1:3000")
		opt.Header.Set("Access-Control-Request-Method", tc.method)
		opt.Header.Set("Access-Control-Request-Headers", tc.reqHdr)
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, opt)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204 for OPTIONS %s, got %d body=%s", tc.path, rec.Code, rec.Body.String())
		}
	}
	sbGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+mediaProj+"/storyboard/status", nil)
	sbGet.RemoteAddr = "127.0.0.1:12345"
	sbGet.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, sbGet)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"profiles"`) {
		t.Fatalf("expected 200 storyboard status, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(logBuf.String(), "/storyboard/") {
		t.Fatalf("storyboard routes must suppress Gin default logger, got log: %s", logBuf.String())
	}
}
