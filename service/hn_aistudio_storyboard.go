package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	hnAIStudioDefaultEndpoint = "https://generativelanguage.googleapis.com"
	hnAIStudioDefaultModel    = "gemini-2.5-flash"
	hnAIStudioHTTPTimeout     = 90 * time.Second
	hnAIStudioMaxRespBytes    = 4 << 20
)

var (
	// ErrHNStoryboardRateLimited indicates AI Studio API returned HTTP 429 rate/quota limit.
	ErrHNStoryboardRateLimited = errors.New("HN_STORYBOARD_RATE_LIMITED")
)

var hnAIStudioAllowedModels = []string{
	"gemini-2.5-flash",
	"gemini-2.5-pro",
	"gemini-2.5-flash-lite",
}

// HNAIStudioStatus reports strictly non-secret backend readiness for Google AI Studio API.
type HNAIStudioStatus struct {
	Configured   bool     `json:"configured"`
	DefaultModel string   `json:"defaultModel"`
	Models       []string `json:"models"`
}

// Testable seam for AI Studio API base URL (defaults to official Google AI Studio host).
var hnAIStudioBaseURL = func() string {
	return hnAIStudioDefaultEndpoint
}

func newHNAIStudioHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyFromEnvironment
	return &http.Client{
		Transport: transport,
		Timeout:   hnAIStudioHTTPTimeout,
		// Never follow redirects when sending x-goog-api-key header.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

var defaultHNAIStudioHTTPClient = newHNAIStudioHTTPClient()

// Testable seam for HTTP client used by AI Studio storyboard breakdown.
var hnAIStudioHTTPClient = func() *http.Client {
	return defaultHNAIStudioHTTPClient
}

func resolveHNAIStudioAPIKey() (string, bool) {
	for _, envName := range []string{"HN_GEMINI_API_KEY", "GEMINI_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			return v, true
		}
	}
	return "", false
}

func normalizeHNAIStudioModel(raw string) (string, error) {
	m := strings.TrimSpace(raw)
	if m == "" {
		return hnAIStudioDefaultModel, nil
	}
	for _, allowed := range hnAIStudioAllowedModels {
		if m == allowed {
			return m, nil
		}
	}
	return "", ErrHNStoryboardInput
}

// InspectHNAIStudioStatus returns strictly non-secret AI Studio API availability.
func InspectHNAIStudioStatus() HNAIStudioStatus {
	_, ok := resolveHNAIStudioAPIKey()
	models := make([]string, len(hnAIStudioAllowedModels))
	copy(models, hnAIStudioAllowedModels)
	return HNAIStudioStatus{
		Configured:   ok,
		DefaultModel: hnAIStudioDefaultModel,
		Models:       models,
	}
}

func buildHNAIStudioRequestBody(prompt string) ([]byte, error) {
	reqPayload := map[string]any{
		"contents": []map[string]any{
			{
				"role": "user",
				"parts": []map[string]any{
					{"text": prompt},
				},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0.7,
			"responseMimeType": "application/json",
			"responseSchema": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"title": map[string]any{"type": "STRING"},
					"shots": map[string]any{
						"type": "ARRAY",
						"items": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"shotIndex":       map[string]any{"type": "INTEGER"},
								"title":           map[string]any{"type": "STRING"},
								"visualPrompt":    map[string]any{"type": "STRING"},
								"cameraMotion":    map[string]any{"type": "STRING"},
								"durationSeconds": map[string]any{"type": "INTEGER"},
								"subtitleText":    map[string]any{"type": "STRING"},
								"referenceHints": map[string]any{
									"type":  "ARRAY",
									"items": map[string]any{"type": "STRING"},
								},
							},
							"required": []string{"shotIndex", "title", "visualPrompt", "durationSeconds"},
						},
					},
				},
				"required": []string{"title", "shots"},
			},
		},
	}
	return json.Marshal(reqPayload)
}

func runHNAIStudioStoryboardRequest(ctx context.Context, model, prompt string) (string, error) {
	apiKey, ok := resolveHNAIStudioAPIKey()
	if !ok {
		return "", ErrHNStoryboardAuthRequired
	}
	bodyBytes, err := buildHNAIStudioRequestBody(prompt)
	if err != nil {
		return "", err
	}

	baseURL := strings.TrimRight(hnAIStudioBaseURL(), "/")
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", baseURL, model)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", ErrHNStoryboardExecution
	}
	req.Header.Set("Content-Type", "application/json")
	// Strictly pass key via request header rather than URL query string.
	req.Header.Set("x-goog-api-key", apiKey)

	resp, err := hnAIStudioHTTPClient().Do(req)
	if err != nil {
		return "", ErrHNStoryboardExecution
	}
	defer resp.Body.Close()

	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, hnAIStudioMaxRespBytes+1))
	if readErr != nil || len(rawResp) > hnAIStudioMaxRespBytes {
		return "", ErrHNStoryboardExecution
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", ErrHNStoryboardAuthRequired
	case resp.StatusCode == http.StatusTooManyRequests:
		return "", ErrHNStoryboardRateLimited
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return "", ErrHNStoryboardExecution
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return "", ErrHNStoryboardExecution
	}
	for _, cand := range parsed.Candidates {
		var combined strings.Builder
		for _, part := range cand.Content.Parts {
			if strings.TrimSpace(part.Text) != "" {
				combined.WriteString(part.Text)
			}
		}
		if text := strings.TrimSpace(combined.String()); text != "" {
			return text, nil
		}
	}
	return "", ErrHNStoryboardExecution
}
