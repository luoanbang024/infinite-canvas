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
}
