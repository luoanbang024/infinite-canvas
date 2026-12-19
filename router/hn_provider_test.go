package router

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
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
}
