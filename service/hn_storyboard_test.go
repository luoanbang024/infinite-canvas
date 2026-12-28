package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSanitizedGeminiCLIEnvStripsBillingVars(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "secret-api-key")
	t.Setenv("GOOGLE_API_KEY", "secret-google-key")
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "true")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "some-gcp-proj")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/tmp/adc.json")

	env := buildSanitizedGeminiCLIEnv("/tmp/profile-pro-1")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, forbidden := range []string{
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
