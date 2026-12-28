package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSanitizedGeminiCLIEnvStripsBillingVars(t *testing.T) {
	t.Setenv("HN_GEMINI_API_KEY", "secret-hn-gemini-key")
	t.Setenv("GEMINI_API_KEY", "secret-api-key")
	t.Setenv("GOOGLE_API_KEY", "secret-google-key")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "true")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "some-gcp-proj")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/tmp/adc.json")

	env := buildSanitizedGeminiCLIEnv("/tmp/profile-pro-1")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, forbidden := range []string{
		"\nHN_GEMINI_API_KEY=",
		"\nGEMINI_API_KEY=",
		"\nGOOGLE_API_KEY=",
		"\nGOOGLE_GENAI_USE_VERTEXAI=",
		"\nGOOGLE_CLOUD_PROJECT=",
		"\nGOOGLE_APPLICATION_CREDENTIALS=",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("sanitized env must strip %q", forbidden)
		}
	}
	if !strings.Contains(joined, "\nGEMINI_CLI_HOME=/tmp/profile-pro-1\n") {
		t.Fatalf("missing GEMINI_CLI_HOME in sanitized env")
	}
}

func TestStoryboardBreakdownImportAndBatchApply(t *testing.T) {
	root := t.TempDir()
	projectID := "proj-sb-test"
	profilesRoot := filepath.Join(t.TempDir(), "profiles")
	t.Setenv("HN_GEMINI_PROFILES_ROOT", profilesRoot)

	// 1. Read-only status on nonexistent project creates zero directories and detects unauthenticated profiles.
	prevCLI := hnResolveGeminiCLIExecutable
	hnResolveGeminiCLIExecutable = func() (string, bool) { return "/fake/gemini", true }
	t.Cleanup(func() { hnResolveGeminiCLIExecutable = prevCLI })

	st, err := GetHNStoryboardStatus(root, projectID)
	if err != nil {
		t.Fatalf("GetHNStoryboardStatus: %v", err)
	}
	if !st.CLI.Available || st.Draft != nil || len(st.CLI.Profiles) != 3 {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	if _, statErr := os.Stat(filepath.Join(root, projectID)); !os.IsNotExist(statErr) {
		t.Fatalf("GetHNStoryboardStatus must not create project directory")
	}

	// 2. Breakdown fails cleanly with ErrHNStoryboardAuthRequired when pro-1 has no oauth_creds.json.
	_, err = BreakdownHNStoryboardWithGeminiCLI(context.Background(), root, projectID, HNStoryboardBreakdownInput{
		Provider:        "gemini-cli",
		ScriptText:      "清晨海浪拍打着古老的礁石，远方的灯塔缓缓亮起，一只海鸥掠过金色海面。",
		TargetShotCount: 3,
		AspectRatio:     "16:9",
		Model:           "gemini-2.5-pro",
		Profile:         "pro-1",
	})
	if !errors.Is(err, ErrHNStoryboardAuthRequired) {
		t.Fatalf("expected ErrHNStoryboardAuthRequired, got %v", err)
	}

	// 3. Provision fake <profileHome>/.gemini/oauth_creds.json under pro-1 (exact @google/gemini-cli path).
	pro1Dir := filepath.Join(profilesRoot, "pro-1")
	if err := os.MkdirAll(filepath.Join(pro1Dir, ".gemini"), 0700); err != nil {
		t.Fatalf("mkdir pro-1/.gemini: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pro1Dir, ".gemini", "oauth_creds.json"), []byte(`{"ok":true}`), 0600); err != nil {
		t.Fatalf("write oauth_creds: %v", err)
	}

	var capturedProfileHome, capturedModel string
	prevRun := hnRunGeminiCLICommand
	hnRunGeminiCLICommand = func(ctx context.Context, cliBin, profileHome, model, stdinPayload string) ([]byte, error) {
		capturedProfileHome = profileHome
		capturedModel = model
		envelope := `{"session_id":"s1","response":"[2镜] 如下：\n` + "```json\\n" + `{\"title\":\"晨光海浪短片\",\"shots\":[{\"shotIndex\":1,\"title\":\"远景日出\",\"visualPrompt\":\"金色晨光照亮海面，浪花轻拍黑礁石\",\"cameraMotion\":\"缓慢推进\",\"durationSeconds\":5,\"subtitleText\":\"晨光初现，海浪轻拍礁石\",\"referenceHints\":[\"海边礁石\"]},{\"shotIndex\":2,\"title\":\"海鸥掠海\",\"visualPrompt\":\"一只白色海鸥低空掠过泛金的海浪\",\"cameraMotion\":\"横向跟拍\",\"durationSeconds\":6,\"subtitleText\":\"自由的风掠过海面\"}]}` + "\\n```" + `"}` + "\ntrailing diagnostic line\n"
		return []byte(envelope), nil
	}
	t.Cleanup(func() { hnRunGeminiCLICommand = prevRun })

	draft, err := BreakdownHNStoryboardWithGeminiCLI(context.Background(), root, projectID, HNStoryboardBreakdownInput{
		Provider:        "gemini-cli",
		ScriptText:      "清晨海浪拍打着古老的礁石，远方的灯塔缓缓亮起，一只海鸥掠过金色海面。",
		TargetShotCount: 2,
		AspectRatio:     "16:9",
		StyleHint:       "柯达 2383 电影胶片感",
		Model:           "gemini-2.5-pro",
		Profile:         "pro-1",
	})
	if err != nil {
		t.Fatalf("BreakdownHNStoryboardWithGeminiCLI: %v", err)
	}
	if capturedProfileHome != pro1Dir || capturedModel != "gemini-2.5-pro" {
		t.Fatalf("unexpected CLI args: profileHome=%q model=%q", capturedProfileHome, capturedModel)
	}
	if draft.Title != "晨光海浪短片" || len(draft.Shots) != 2 || draft.Source != "gemini-cli" {
		t.Fatalf("unexpected breakdown draft: %+v", draft)
	}

	// 4. Manual import from Gemini web markdown fence works with zero CLI calls.
	imported, err := ImportHNStoryboardJSON(root, projectID, HNStoryboardImportInput{
		RawJSON:     "```json\n[{\"title\":\"第一镜\",\"prompt\":\"赛博霓虹雨夜街头\",\"camera\":\"俯拍推进\",\"duration\":5,\"narration\":\"雨落霓虹\"}]\n```",
		AspectRatio: "9:16",
	})
	if err != nil {
		t.Fatalf("ImportHNStoryboardJSON: %v", err)
	}
	if len(imported.Shots) != 1 || imported.Shots[0].SubtitleText != "雨落霓虹" || imported.AspectRatio != "9:16" {
		t.Fatalf("unexpected imported draft: %+v", imported)
	}

	// 5. Batch apply creates HN Shots + locally frozen Generations + persists storyboard.json.
	applied, err := ApplyHNStoryboardToProject(root, projectID, HNStoryboardApplyInput{
		Title:       draft.Title,
		AspectRatio: "16:9",
		StyleHint:   draft.StyleHint,
		Source:      "gemini-cli",
		Model:       "gemini-2.5-pro",
		Profile:     "pro-1",
		Shots:       draft.Shots,
	})
	if err != nil {
		t.Fatalf("ApplyHNStoryboardToProject: %v", err)
	}
	if applied.AppliedCount != 2 || applied.PreparedCount != 2 {
		t.Fatalf("unexpected apply counts: %+v", applied)
	}
	if applied.Draft.Shots[0].AppliedShotID == "" || applied.Draft.Shots[0].AppliedGenID == "" {
		t.Fatalf("expected applied IDs recorded: %+v", applied.Draft.Shots[0])
	}

	// 6. Delete shot 1, append a new unapplied shot at index 1, and re-apply: new shot must NOT collide with sb-shot-002.
	reapplyShots := []HNStoryboardShot{
		applied.Draft.Shots[1],
		{
			ShotIndex:       2,
			Title:           "灯塔特写",
			VisualPrompt:    "金色晨光中灯塔旋转光束划破海雾",
			DurationSeconds: 5,
		},
	}
	reapplied, err := ApplyHNStoryboardToProject(root, projectID, HNStoryboardApplyInput{
		Title:       draft.Title,
		AspectRatio: "16:9",
		Source:      "gemini-cli",
		Shots:       reapplyShots,
	})
	if err != nil {
		t.Fatalf("re-apply after delete+add: %v", err)
	}
	if reapplied.Draft.Shots[0].AppliedNodeID == reapplied.Draft.Shots[1].AppliedNodeID ||
		reapplied.Draft.Shots[0].AppliedShotID == reapplied.Draft.Shots[1].AppliedShotID {
		t.Fatalf("AppliedNodeID/ShotID collision on delete+add+reapply: %+v", reapplied.Draft.Shots)
	}

	// 7. Reject unsafe URL in prompt atomically before writing (400 ErrHNStoryboardInput).
	if _, err := ApplyHNStoryboardToProject(root, projectID, HNStoryboardApplyInput{
		Title:       "不安全提示词",
		AspectRatio: "16:9",
		Shots: []HNStoryboardShot{
			{ShotIndex: 1, Title: "正常", VisualPrompt: "请参考 https://evil.example/img.png 生成", DurationSeconds: 5},
		},
	}); !errors.Is(err, ErrHNStoryboardInput) {
		t.Fatalf("expected ErrHNStoryboardInput for unsafe prompt URL, got %v", err)
	}

	// 8. Verify workbench snapshot now contains all 3 distinct shots and status returns saved draft.
	snap, err := GetHNWorkbenchSnapshot(root, projectID)
	if err != nil || len(snap.Shots) != 3 {
		t.Fatalf("expected 3 shots in workbench, got shots=%d err=%v", len(snap.Shots), err)
	}
	stAfter, err := GetHNStoryboardStatus(root, projectID)
	if err != nil || stAfter.Draft == nil || len(stAfter.Draft.Shots) != 2 {
		t.Fatalf("expected saved draft in status, got %+v err=%v", stAfter, err)
	}
}

func TestStoryboardAIStudioBreakdownAndHeaderOnlyAuth(t *testing.T) {
	root := t.TempDir()
	projectID := "proj-aistudio-sb"

	// 1. Missing API key returns ErrHNStoryboardAuthRequired and status reports configured=false.
	t.Setenv("HN_GEMINI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	if st := InspectHNAIStudioStatus(); st.Configured {
		t.Fatalf("expected aiStudio.Configured=false without key")
	}
	if _, err := BreakdownHNStoryboardWithGeminiCLI(context.Background(), root, projectID, HNStoryboardBreakdownInput{
		Provider:        "ai-studio",
		ScriptText:      "海边灯塔在黎明前亮起，海浪拍打礁石溅起金色水花。",
		TargetShotCount: 2,
		AspectRatio:     "16:9",
		Model:           "gemini-3.5-flash-lite",
	}); !errors.Is(err, ErrHNStoryboardAuthRequired) {
		t.Fatalf("expected ErrHNStoryboardAuthRequired when key missing, got %v", err)
	}

	// 2. Stub Google AI Studio REST endpoint and verify header-only x-goog-api-key + responseSchema.
	var gotKeyHeader, gotQuery, gotPath string
	var gotReq map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKeyHeader = r.Header.Get("x-goog-api-key")
		gotQuery = r.URL.RawQuery
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"title\":\"灯塔破晓\",\"shots\":[{\"shotIndex\":1,\"title\":\"远景灯塔\",\"visualPrompt\":\"黎明前的黑色礁石与旋转灯塔光束\",\"cameraMotion\":\"缓慢推进\",\"durationSeconds\":5,\"subtitleText\":\"黎明将至\"},{\"shotIndex\":2,\"title\":\"金色浪花\",\"visualPrompt\":\"第一缕阳光照亮翻涌的海浪\",\"cameraMotion\":\"低角度跟拍\",\"durationSeconds\":5,\"subtitleText\":\"曙光初现\"}]}"}]}}]}`))
	}))
	defer srv.Close()

	prevBase := hnAIStudioBaseURL
	prevClient := hnAIStudioHTTPClient
	hnAIStudioBaseURL = func() string { return srv.URL }
	hnAIStudioHTTPClient = func() *http.Client { return srv.Client() }
	t.Cleanup(func() {
		hnAIStudioBaseURL = prevBase
		hnAIStudioHTTPClient = prevClient
	})

	t.Setenv("HN_GEMINI_API_KEY", "test-aistudio-key-xyz")
	if st := InspectHNAIStudioStatus(); !st.Configured || st.DefaultModel != "gemini-3.5-flash-lite" {
		t.Fatalf("unexpected configured AI Studio status: %+v", st)
	}

	draft, err := BreakdownHNStoryboardWithGeminiCLI(context.Background(), root, projectID, HNStoryboardBreakdownInput{
		ScriptText:      "海边灯塔在黎明前亮起，海浪拍打礁石溅起金色水花。",
		TargetShotCount: 2,
		AspectRatio:     "16:9",
		Model:           "gemini-3.8-flash",
	})
	if err != nil {
		t.Fatalf("AI Studio breakdown failed: %v", err)
	}
	if gotKeyHeader != "test-aistudio-key-xyz" || gotQuery != "" || gotPath != "/v1beta/models/gemini-3.8-flash:generateContent" {
		t.Fatalf("unexpected request auth/path: key=%q query=%q path=%q", gotKeyHeader, gotQuery, gotPath)
	}
	if draft.Title != "灯塔破晓" || len(draft.Shots) != 2 || draft.Source != "ai-studio" || draft.Model != "gemini-3.8-flash" {
		t.Fatalf("unexpected AI Studio draft: %+v", draft)
	}
	genCfg, _ := gotReq["generationConfig"].(map[string]any)
	if genCfg["responseMimeType"] != "application/json" || genCfg["responseSchema"] == nil {
		t.Fatalf("expected structured responseSchema in AI Studio payload, got %+v", genCfg)
	}

	// 3. Apply draft sourced from ai-studio succeeds cleanly.
	applied, err := ApplyHNStoryboardToProject(root, projectID, HNStoryboardApplyInput{
		Title:       draft.Title,
		AspectRatio: draft.AspectRatio,
		Source:      "ai-studio",
		Model:       "gemini-3.8-flash",
		Shots:       draft.Shots,
	})
	if err != nil || applied.AppliedCount != 2 || applied.PreparedCount != 2 {
		t.Fatalf("ApplyHNStoryboardToProject ai-studio failed: %+v err=%v", applied, err)
	}
}

func TestStoryboardAIStudioSecurityAndErrorHandling(t *testing.T) {
	t.Setenv("HN_GEMINI_API_KEY", "test-aistudio-key-sec")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")

	// 1. Real AI Studio client must NOT follow 302 redirects (prevents x-goog-api-key leakage).
	redirectHits := 0
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal", http.StatusFound)
	}))
	defer redirectSrv.Close()

	prevBase := hnAIStudioBaseURL
	prevClient := hnAIStudioHTTPClient
	t.Cleanup(func() {
		hnAIStudioBaseURL = prevBase
		hnAIStudioHTTPClient = prevClient
	})

	realClient := newHNAIStudioHTTPClient()
	hnAIStudioHTTPClient = func() *http.Client { return realClient }
	hnAIStudioBaseURL = func() string { return redirectSrv.URL }

	if _, err := runHNAIStudioStoryboardRequest(context.Background(), "gemini-3.5-flash-lite", "test prompt"); !errors.Is(err, ErrHNStoryboardExecution) {
		t.Fatalf("expected ErrHNStoryboardExecution on 302 redirect, got %v", err)
	}
	if redirectHits != 0 {
		t.Fatalf("redirect target received %d hits; x-goog-api-key must never follow redirects", redirectHits)
	}

	// 2. Status code mapping, malformed JSON, and >4 MiB response cap.
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{name: "400 api key invalid", status: http.StatusBadRequest, body: `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`, wantErr: ErrHNStoryboardAuthRequired},
		{name: "400 geo blocked", status: http.StatusBadRequest, body: `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`, wantErr: ErrHNStoryboardGeoBlocked},
		{name: "401 unauthorized", status: http.StatusUnauthorized, body: `{"error":{"message":"bad key"}}`, wantErr: ErrHNStoryboardAuthRequired},
		{name: "403 forbidden", status: http.StatusForbidden, body: `{"error":{"message":"forbidden"}}`, wantErr: ErrHNStoryboardAuthRequired},
		{name: "404 model not found", status: http.StatusNotFound, body: `{"error":{"code":404,"status":"NOT_FOUND","message":"This model is no longer available to new users."}}`, wantErr: ErrHNStoryboardModelNotFound},
		{name: "429 rate limited", status: http.StatusTooManyRequests, body: `{"error":{"status":"RESOURCE_EXHAUSTED","message":"quota"}}`, wantErr: ErrHNStoryboardRateLimited},
		{name: "503 overloaded", status: http.StatusServiceUnavailable, body: `{"error":{"status":"UNAVAILABLE","message":"The model is overloaded."}}`, wantErr: ErrHNStoryboardOverloaded},
		{name: "500 server error", status: http.StatusInternalServerError, body: `{"error":{"message":"boom"}}`, wantErr: ErrHNStoryboardExecution},
		{name: "malformed json", status: http.StatusOK, body: `{not-valid-json`, wantErr: ErrHNStoryboardExecution},
		{name: "oversized response", status: http.StatusOK, body: strings.Repeat("a", hnAIStudioMaxRespBytes+128), wantErr: ErrHNStoryboardExecution},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			hnAIStudioBaseURL = func() string { return srv.URL }
			if _, err := runHNAIStudioStoryboardRequest(context.Background(), "gemini-3.5-flash-lite", "test prompt"); !errors.Is(err, tc.wantErr) {
				t.Fatalf("case %s: expected %v, got %v", tc.name, tc.wantErr, err)
			}
		})
	}

	// 3. Skip Gemini 2.5 thought=true parts and redact AIza keys in diagnostic sanitizer.
	thoughtSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"thought":true,"text":"Thinking with {braces}"},{"text":"{\"title\":\"OK\",\"shots\":[]}"}]}}]}`))
	}))
	defer thoughtSrv.Close()
	hnAIStudioBaseURL = func() string { return thoughtSrv.URL }
	gotText, err := runHNAIStudioStoryboardRequest(context.Background(), "gemini-3.5-flash-lite", "test prompt")
	if err != nil || gotText != `{"title":"OK","shots":[]}` {
		t.Fatalf("expected thought part skipped, got text=%q err=%v", gotText, err)
	}
	if redacted := sanitizeHNAIStudioDiagnostic("bad key AIzaSyAbCdEf1234567890xyz"); strings.Contains(redacted, "AIzaSy") || !strings.Contains(redacted, "[REDACTED_KEY]") {
		t.Fatalf("expected AIza key redacted, got %q", redacted)
	}
}
