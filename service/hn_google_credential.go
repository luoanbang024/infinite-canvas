package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	HNGoogleInteractionsIdentity     = "google-agent-platform-interactions-v1beta1"
	HNGoogleInteractionsDefaultModel = "gemini-omni-1.2-flash"
	HNGoogleDefaultLocation          = "global"
	HNGoogleDeliveryInline           = "inline"
	HNGoogleDeliveryURI              = "uri"
)

var (
	ErrHNGoogleUnconfigured = errors.New("Google video provider is not configured")
	ErrHNGoogleAuthFailed   = errors.New("Google backend ADC token acquisition failed")
	hnGCPProjectIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	hnGCPLocationPattern    = regexp.MustCompile(`^[a-z0-9-]{2,64}$`)
	hnGCSBucketPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,61}[a-z0-9]$`)
	hnGoogleModelPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,127}$`)
)

// HNGoogleConfig holds non-secret backend configuration for Google video generation.
// Credentials are never stored in config structs, SQLite, or browser state.
type HNGoogleConfig struct {
	ProjectID    string
	Location     string
	DefaultModel string
	DeliveryMode string // "inline" (default) or "uri"
	OutputBucket string // required only when DeliveryMode == "uri"
}

// HNGoogleTokenSource mints short-lived OAuth2 access tokens strictly inside the backend.
type HNGoogleTokenSource interface {
	AccessToken(ctx context.Context) (string, error)
	Available() bool
	AuthMode() string
}

// GCloudADCTokenSource acquires a short-lived Bearer token from the host's configured
// Google Application Default Credentials via gcloud without reading or exposing ADC files.
type GCloudADCTokenSource struct {
	Executable string
	Timeout    time.Duration
}

func resolveGCloudExecutable(explicit string) (string, bool) {
	if strings.TrimSpace(explicit) != "" {
		if path, err := exec.LookPath(strings.TrimSpace(explicit)); err == nil {
			return path, true
		}
		return "", false
	}
	candidates := []string{"gcloud"}
	if runtime.GOOS == "windows" {
		// On Windows PowerShell with Restricted ExecutionPolicy, gcloud.cmd executes reliably.
		candidates = []string{"gcloud.cmd", "gcloud"}
	}
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return path, true
		}
	}
	return "", false
}

func (s GCloudADCTokenSource) Available() bool {
	_, ok := resolveGCloudExecutable(s.Executable)
	return ok
}

func (s GCloudADCTokenSource) AuthMode() string {
	return "adc"
}

func (s GCloudADCTokenSource) AccessToken(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", ErrHNGoogleAuthFailed
	}
	exe, ok := resolveGCloudExecutable(s.Executable)
	if !ok {
		return "", ErrHNGoogleAuthFailed
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, exe, "auth", "application-default", "print-access-token")
	cmd.Stdin = bytes.NewReader(nil)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", ErrHNGoogleAuthFailed
	}
	token := strings.TrimSpace(stdout.String())
	if !validBearerToken(token) {
		return "", ErrHNGoogleAuthFailed
	}
	return token, nil
}

func validBearerToken(token string) bool {
	if len(token) < 16 || len(token) > 4096 {
		return false
	}
	for i := 0; i < len(token); i++ {
		ch := token[i]
		if ch <= 32 || ch >= 127 {
			return false
		}
	}
	return true
}

// HNGoogleConfigFromEnv reads strictly non-secret Google provider settings from the backend environment.
func HNGoogleConfigFromEnv() HNGoogleConfig {
	location := strings.TrimSpace(os.Getenv("HN_GOOGLE_LOCATION"))
	if location == "" {
		location = HNGoogleDefaultLocation
	}
	model := strings.TrimSpace(os.Getenv("HN_GOOGLE_MODEL"))
	if model == "" {
		model = HNGoogleInteractionsDefaultModel
	}
	delivery := strings.ToLower(strings.TrimSpace(os.Getenv("HN_GOOGLE_DELIVERY_MODE")))
	if delivery == "" {
		delivery = HNGoogleDeliveryInline
	}
	return HNGoogleConfig{
		ProjectID:    strings.TrimSpace(os.Getenv("HN_GOOGLE_PROJECT_ID")),
		Location:     location,
		DefaultModel: model,
		DeliveryMode: delivery,
		OutputBucket: strings.TrimSpace(os.Getenv("HN_GOOGLE_OUTPUT_BUCKET")),
	}
}

func (c HNGoogleConfig) Validate() error {
	if !hnGCPProjectIDPattern.MatchString(c.ProjectID) {
		return ErrHNGoogleUnconfigured
	}
	if !hnGCPLocationPattern.MatchString(c.Location) {
		return ErrHNGoogleUnconfigured
	}
	if !hnGoogleModelPattern.MatchString(c.DefaultModel) {
		return ErrHNGoogleUnconfigured
	}
	switch c.DeliveryMode {
	case HNGoogleDeliveryInline:
	case HNGoogleDeliveryURI:
		if !hnGCSBucketPattern.MatchString(c.OutputBucket) || strings.Contains(c.OutputBucket, "..") {
			return ErrHNGoogleUnconfigured
		}
	default:
		return ErrHNGoogleUnconfigured
	}
	return nil
}
