package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHNStoryboardHandlersImportApplyAndValidation(t *testing.T) {
	root := t.TempDir()
	projectID := "proj-sb-http"
	t.Setenv("HN_PROJECTS_ROOT", root)
	t.Setenv("HN_GEMINI_PROFILES_ROOT", t.TempDir())

	// 1. GET status -> 200 + Cache-Control: no-store.
	reqStatus := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/storyboard/status", nil)
	reqStatus.RemoteAddr = "127.0.0.1:12345"
	reqStatus.Header.Set("X-HN-Local-Request", "1")
	rec := httptest.NewRecorder()
	HNStoryboardStatus(rec, reqStatus, projectID)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"profiles"`) {
		t.Fatalf("expected 200 storyboard status, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. POST import -> 200 with structured shots.
	importBody := `{"rawJson":"{\"title\":\"雨夜短片\",\"shots\":[{\"title\":\"霓虹开场\",\"visualPrompt\":\"雨夜东京街头倒映霓虹灯光\",\"cameraMotion\":\"缓慢推进\",\"durationSeconds\":5,\"subtitleText\":\"雨夜降临\"}]}","aspectRatio":"16:9"}`
	reqImport := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/storyboard/import", strings.NewReader(importBody))
	reqImport.RemoteAddr = "127.0.0.1:12345"
	reqImport.Header.Set("X-HN-Local-Request", "1")
	reqImport.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	HNStoryboardImport(rec, reqImport, projectID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"title":"雨夜短片"`) {
		t.Fatalf("expected 200 storyboard import, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. POST apply -> 200 creates shot & frozen generation locally.
	applyBody := `{"title":"雨夜短片","aspectRatio":"16:9","source":"manual-import","shots":[{"shotIndex":1,"title":"霓虹开场","visualPrompt":"雨夜东京街头倒映霓虹灯光","cameraMotion":"缓慢推进","durationSeconds":5,"subtitleText":"雨夜降临"}]}`
	reqApply := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/storyboard/apply", strings.NewReader(applyBody))
	reqApply.RemoteAddr = "127.0.0.1:12345"
	reqApply.Header.Set("X-HN-Local-Request", "1")
	reqApply.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	HNStoryboardApply(rec, reqApply, projectID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"preparedCount":1`) {
		t.Fatalf("expected 200 storyboard apply, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Reject unknown field on breakdown -> 400.
	reqBad := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/storyboard/breakdown", strings.NewReader(`{"scriptText":"abcdefghijkl","unknown":1}`))
	reqBad.RemoteAddr = "127.0.0.1:12345"
	reqBad.Header.Set("X-HN-Local-Request", "1")
	reqBad.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	HNStoryboardBreakdown(rec, reqBad, projectID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 5. Security gates: non-loopback, missing header, Authorization, Cookie, query param, non-empty GET body.
	negCases := []struct {
		name     string
		remote   string
		url      string
		hdrs     map[string]string
		body     string
		wantCode int
	}{
		{"non-loopback", "10.0.0.2:1234", "http://127.0.0.1:8080/api/hn/projects/" + projectID + "/storyboard/status", map[string]string{"X-HN-Local-Request": "1"}, "", http.StatusForbidden},
		{"missing-local-hdr", "127.0.0.1:1234", "http://127.0.0.1:8080/api/hn/projects/" + projectID + "/storyboard/status", nil, "", http.StatusForbidden},
		{"authorization-hdr", "127.0.0.1:1234", "http://127.0.0.1:8080/api/hn/projects/" + projectID + "/storyboard/status", map[string]string{"X-HN-Local-Request": "1", "Authorization": "Bearer tok"}, "", http.StatusForbidden},
		{"cookie-hdr", "127.0.0.1:1234", "http://127.0.0.1:8080/api/hn/projects/" + projectID + "/storyboard/status", map[string]string{"X-HN-Local-Request": "1", "Cookie": "sid=1"}, "", http.StatusForbidden},
		{"query-param", "127.0.0.1:1234", "http://127.0.0.1:8080/api/hn/projects/" + projectID + "/storyboard/status?foo=bar", map[string]string{"X-HN-Local-Request": "1"}, "", http.StatusForbidden},
		{"non-empty-get-body", "127.0.0.1:1234", "http://127.0.0.1:8080/api/hn/projects/" + projectID + "/storyboard/status", map[string]string{"X-HN-Local-Request": "1"}, "x", http.StatusBadRequest},
	}
	for _, tc := range negCases {
		var r *http.Request
		if tc.body != "" {
			r = httptest.NewRequest(http.MethodGet, tc.url, strings.NewReader(tc.body))
		} else {
			r = httptest.NewRequest(http.MethodGet, tc.url, nil)
		}
		r.RemoteAddr = tc.remote
		for k, v := range tc.hdrs {
			r.Header.Set(k, v)
		}
		rec = httptest.NewRecorder()
		HNStoryboardStatus(rec, r, projectID)
		if rec.Code != tc.wantCode {
			t.Fatalf("case %s: got %d want %d body=%s", tc.name, rec.Code, tc.wantCode, rec.Body.String())
		}
	}
}
