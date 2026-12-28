package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	// ErrHNStoryboardInput indicates invalid storyboard breakdown/import/apply parameters.
	ErrHNStoryboardInput = errors.New("HN_STORYBOARD_INPUT")
	// ErrHNStoryboardUnavailable indicates Gemini CLI binary is not installed or unreachable.
	ErrHNStoryboardUnavailable = errors.New("HN_STORYBOARD_CLI_UNAVAILABLE")
	// ErrHNStoryboardAuthRequired indicates the selected Gemini CLI profile has not completed Google login.
	ErrHNStoryboardAuthRequired = errors.New("HN_STORYBOARD_AUTH_REQUIRED")
	// ErrHNStoryboardExecution indicates Gemini CLI failed or returned unparseable storyboard output.
	ErrHNStoryboardExecution = errors.New("HN_STORYBOARD_EXECUTION_FAILED")
)

const (
	hnGeminiCLITimeout       = 120 * time.Second
	hnGeminiCLIMaxStdout     = 4 << 20
	hnGeminiCLIMaxStderr     = 256 << 10
	hnGeminiCLIDefaultModel  = "gemini-2.5-pro"
	hnGeminiDefaultProfileID = "default"
)

// HNGeminiCLIProfileStatus describes login readiness for one isolated Gemini CLI account profile.
// Strictly contains zero host paths, emails, or token contents.
type HNGeminiCLIProfileStatus struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	Authenticated bool   `json:"authenticated"`
}

// HNGeminiCLIStatus reports local Gemini CLI availability and per-profile login status.
type HNGeminiCLIStatus struct {
	Available bool                       `json:"available"`
	Models    []string                   `json:"models"`
	Profiles  []HNGeminiCLIProfileStatus `json:"profiles"`
}

var hnGeminiAllowedModels = []string{
	"gemini-2.5-pro",
	"auto",
	"gemini-3.5-flash",
	"gemini-3.1-flash-lite",
}

type hnGeminiProfileSpec struct {
	ID    string
	Label string
}

var hnGeminiProfileSpecs = []hnGeminiProfileSpec{
	{ID: "default", Label: "默认账号"},
	{ID: "pro-1", Label: "Pro 账号 1"},
	{ID: "pro-2", Label: "Pro 账号 2"},
}

// Testable seam for locating the gemini CLI binary.
var hnResolveGeminiCLIExecutable = func() (string, bool) {
	if explicit := strings.TrimSpace(os.Getenv("HN_GEMINI_CLI_PATH")); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && info.Mode().IsRegular() {
			return explicit, true
		}
		return "", false
	}
	candidates := []string{"gemini"}
	if runtime.GOOS == "windows" {
		candidates = []string{"gemini.exe", "gemini.cmd", "gemini"}
	}
	for _, name := range candidates {
		if p, err := exec.LookPath(name); err == nil && strings.TrimSpace(p) != "" {
			return p, true
		}
	}
	// Workspace-isolated toolchain fallback relative to cwd (when running inside app/infinite-canvas).
	if wd, err := os.Getwd(); err == nil {
		for _, rel := range []string{
			filepath.Join("..", "..", "temp", "toolchain", "gemini-cli", "node_modules", ".bin", "gemini.exe"),
			filepath.Join("..", "..", "temp", "toolchain", "gemini-cli", "node_modules", ".bin", "gemini"),
			filepath.Join("temp", "toolchain", "gemini-cli", "node_modules", ".bin", "gemini.exe"),
		} {
			full := filepath.Clean(filepath.Join(wd, rel))
			if info, statErr := os.Stat(full); statErr == nil && info.Mode().IsRegular() {
				return full, true
			}
		}
	}
	return "", false
}

// Testable seam for executing the Gemini CLI subprocess.
var hnRunGeminiCLICommand = runHNGeminiCLISubprocess

func normalizeHNGeminiModel(raw string) (string, error) {
	m := strings.TrimSpace(raw)
	if m == "" {
		return hnGeminiCLIDefaultModel, nil
	}
	for _, allowed := range hnGeminiAllowedModels {
		if m == allowed {
			return m, nil
		}
	}
	return "", ErrHNStoryboardInput
}

func normalizeHNGeminiProfile(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return hnGeminiDefaultProfileID, nil
	}
	for _, spec := range hnGeminiProfileSpecs {
		if p == spec.ID {
			return p, nil
		}
	}
	return "", ErrHNStoryboardInput
}

func resolveHNGeminiProfilesRoot(projectsRoot string) string {
	if explicit := strings.TrimSpace(os.Getenv("HN_GEMINI_PROFILES_ROOT")); explicit != "" {
		return filepath.Clean(explicit)
	}
	if strings.TrimSpace(projectsRoot) != "" {
		return filepath.Join(filepath.Clean(projectsRoot), ".gemini-profiles")
	}
	return ""
}

func hasHNGeminiOAuthCreds(profileHome string) bool {
	if strings.TrimSpace(profileHome) == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(profileHome, ".gemini", "oauth_creds.json"))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func resolveHNGeminiProfileHome(projectsRoot, profile string) string {
	base := resolveHNGeminiProfilesRoot(projectsRoot)
	if profile == hnGeminiDefaultProfileID {
		if base != "" {
			isolated := filepath.Join(base, hnGeminiDefaultProfileID)
			if hasHNGeminiOAuthCreds(isolated) {
				return isolated
			}
		}
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			if hasHNGeminiOAuthCreds(home) {
				return home
			}
		}
		if base != "" {
			return filepath.Join(base, hnGeminiDefaultProfileID)
		}
		return ""
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, profile)
}

// InspectHNGeminiCLIStatus returns local Gemini CLI availability and per-profile login status strictly read-only.
func InspectHNGeminiCLIStatus(projectsRoot string) HNGeminiCLIStatus {
	_, ok := hnResolveGeminiCLIExecutable()
	profiles := make([]HNGeminiCLIProfileStatus, 0, len(hnGeminiProfileSpecs))
	for _, spec := range hnGeminiProfileSpecs {
		dir := resolveHNGeminiProfileHome(projectsRoot, spec.ID)
		profiles = append(profiles, HNGeminiCLIProfileStatus{
			ID:            spec.ID,
			Label:         spec.Label,
			Authenticated: hasHNGeminiOAuthCreds(dir),
		})
	}
	models := make([]string, len(hnGeminiAllowedModels))
	copy(models, hnGeminiAllowedModels)
	return HNGeminiCLIStatus{
		Available: ok,
		Models:    models,
		Profiles:  profiles,
	}
}

// buildSanitizedGeminiCLIEnv strips API Key / Vertex AI env vars so Gemini CLI strictly uses
// the user's Login-with-Google Pro subscription quota under the isolated profile home.
func buildSanitizedGeminiCLIEnv(profileHome string) []string {
	stripped := map[string]bool{
		"HN_GEMINI_API_KEY":                   true,
		"GEMINI_API_KEY":                      true,
		"GOOGLE_API_KEY":                     true,
		"GOOGLE_GENAI_USE_VERTEXAI":          true,
		"GOOGLE_CLOUD_PROJECT":               true,
		"GOOGLE_CLOUD_PROJECT_ID":            true,
		"GOOGLE_CLOUD_QUOTA_PROJECT":         true,
		"GOOGLE_CLOUD_ACCESS_TOKEN":          true,
		"GOOGLE_CLOUD_LOCATION":              true,
		"GCLOUD_PROJECT":                     true,
		"GOOGLE_APPLICATION_CREDENTIALS":     true,
		"GEMINI_CLI_USE_COMPUTE_ADC":         true,
		"GEMINI_FORCE_ENCRYPTED_FILE_STORAGE": true,
		"GOOGLE_GEMINI_BASE_URL":             true,
		"GOOGLE_VERTEX_BASE_URL":             true,
		"GEMINI_CLI_HOME":                    true,
		"NO_COLOR":                           true,
	}
	src := os.Environ()
	out := make([]string, 0, len(src)+4)
	for _, kv := range src {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			continue
		}
		keyUpper := strings.ToUpper(kv[:idx])
		if stripped[keyUpper] {
			continue
		}
		out = append(out, kv)
	}
	if strings.TrimSpace(profileHome) != "" {
		out = append(out, "GEMINI_CLI_HOME="+profileHome)
	}
	out = append(out, "NO_COLOR=1")
	return out
}

func runHNGeminiCLISubprocess(ctx context.Context, cliBin, profileHome, model, stdinPayload string) ([]byte, error) {
	workDir, err := os.MkdirTemp("", "hn-gem-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(workDir)

	args := []string{
		"--skip-trust",
		"--approval-mode", "plan",
		"-o", "json",
	}
	if model != "" && model != "auto" {
		args = append(args, "-m", model)
	}
	args = append(args, "-p", "请严格根据标准输入中的剧本内容输出纯 JSON 分镜结果，不要附加任何解释或 Markdown 围栏。")

	runCtx, cancel := context.WithTimeout(ctx, hnGeminiCLITimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, cliBin, args...)
	cmd.Dir = workDir
	cmd.Env = buildSanitizedGeminiCLIEnv(profileHome)
	cmd.Stdin = strings.NewReader(stdinPayload)

	var stdout cappedBuffer
	stdout.limit = hnGeminiCLIMaxStdout
	var stderr cappedBuffer
	stderr.limit = hnGeminiCLIMaxStderr
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errText := strings.ToLower(string(stderr.Bytes()) + " " + string(stdout.Bytes()))
		if strings.Contains(errText, "login") || strings.Contains(errText, "oauth") || strings.Contains(errText, "authenticate") || strings.Contains(errText, "unauthorized") {
			return nil, ErrHNStoryboardAuthRequired
		}
		return nil, fmt.Errorf("%w: exit failed", ErrHNStoryboardExecution)
	}
	return stdout.Bytes(), nil
}

func extractHNGeminiCLIResponseText(raw []byte) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", ErrHNStoryboardExecution
	}
	// Gemini CLI `-o json` returns an envelope like {"session_id": "...", "response": "..."}.
	// Use json.NewDecoder starting at the first '{' so both leading and trailing diagnostic lines are ignored.
	start := strings.IndexByte(trimmed, '{')
	if start >= 0 {
		var envelope struct {
			Response string `json:"response"`
			Error    any    `json:"error"`
		}
		dec := json.NewDecoder(strings.NewReader(trimmed[start:]))
		if dec.Decode(&envelope) == nil {
			if envelope.Error != nil && strings.TrimSpace(envelope.Response) == "" {
				return "", ErrHNStoryboardExecution
			}
			if strings.TrimSpace(envelope.Response) != "" {
				return strings.TrimSpace(envelope.Response), nil
			}
		}
	}
	return trimmed, nil
}
