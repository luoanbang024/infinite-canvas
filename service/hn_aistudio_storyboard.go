package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	hnAIStudioDefaultEndpoint = "https://generativelanguage.googleapis.com"
	hnAIStudioDefaultModel    = "gemini-3.5-flash-lite"
	hnAIStudioHTTPTimeout     = 90 * time.Second
	hnAIStudioMaxRespBytes    = 4 << 20
)

var (
	// ErrHNStoryboardRateLimited indicates AI Studio API returned HTTP 429 rate/quota limit.
	ErrHNStoryboardRateLimited = errors.New("HN_STORYBOARD_RATE_LIMITED")
	// ErrHNStoryboardGeoBlocked indicates the outbound proxy/IP region is not supported by Google AI Studio.
	ErrHNStoryboardGeoBlocked = errors.New("HN_STORYBOARD_GEO_BLOCKED")
	// ErrHNStoryboardOverloaded indicates AI Studio returned HTTP 503 service unavailable/overloaded.
	ErrHNStoryboardOverloaded = errors.New("HN_STORYBOARD_OVERLOADED")
	// ErrHNStoryboardModelNotFound indicates AI Studio returned HTTP 404 for a deprecated/unavailable model.
	ErrHNStoryboardModelNotFound = errors.New("HN_STORYBOARD_MODEL_NOT_FOUND")

	hnAIStudioKeyLikePattern = regexp.MustCompile(`AIza[0-9A-Za-z\-_]{10,}`)
)

var hnAIStudioAllowedModels = []string{
	"gemini-3.5-flash-lite",
	"gemini-3.8-flash",
	"gemini-3.6-flash",
	"gemini-3-flash-preview",
	"gemini-3.1-pro-preview",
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

func sanitizeHNAIStudioDiagnostic(raw string) string {
	cleaned := hnAIStudioKeyLikePattern.ReplaceAllString(raw, "[REDACTED_KEY]")
	cleaned = strings.ReplaceAll(cleaned, "\r", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	cleaned = strings.TrimSpace(cleaned)
	if len(cleaned) > 180 {
		cleaned = cleaned[:180] + "..."
	}
	return cleaned
}

func classifyHNAIStudioHTTPError(statusCode int, rawResp []byte) (error, string, string) {
	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rawResp, &errBody)
	gStatus := strings.TrimSpace(errBody.Error.Status)
	gMsg := sanitizeHNAIStudioDiagnostic(errBody.Error.Message)
	lowerMsg := strings.ToLower(gMsg)
	hasReason := func(target string) bool {
		for _, d := range errBody.Error.Details {
			if strings.EqualFold(strings.TrimSpace(d.Reason), target) {
				return true
			}
		}
		return false
	}

	switch {
	case strings.Contains(lowerMsg, "user location is not supported") || strings.Contains(lowerMsg, "location is not supported"):
		return ErrHNStoryboardGeoBlocked, gStatus, gMsg
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden ||
		hasReason("API_KEY_INVALID") || strings.Contains(lowerMsg, "api key not valid") || strings.Contains(lowerMsg, "api_key_invalid"):
		return ErrHNStoryboardAuthRequired, gStatus, gMsg
	case statusCode == http.StatusNotFound || strings.EqualFold(gStatus, "NOT_FOUND"):
		return ErrHNStoryboardModelNotFound, gStatus, gMsg
	case statusCode == http.StatusTooManyRequests || strings.EqualFold(gStatus, "RESOURCE_EXHAUSTED"):
		return ErrHNStoryboardRateLimited, gStatus, gMsg
	case statusCode == http.StatusServiceUnavailable || strings.EqualFold(gStatus, "UNAVAILABLE") || strings.Contains(lowerMsg, "overloaded"):
		return ErrHNStoryboardOverloaded, gStatus, gMsg
	default:
		return ErrHNStoryboardExecution, gStatus, gMsg
	}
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
		log.Printf("[hn-storyboard] ai-studio transport error: model=%s err=%s", model, sanitizeHNAIStudioDiagnostic(err.Error()))
		return "", ErrHNStoryboardExecution
	}
	defer resp.Body.Close()

	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, hnAIStudioMaxRespBytes+1))
	if readErr != nil || len(rawResp) > hnAIStudioMaxRespBytes {
		log.Printf("[hn-storyboard] ai-studio response read/size error: model=%s status=%d bytes=%d", model, resp.StatusCode, len(rawResp))
		return "", ErrHNStoryboardExecution
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		mappedErr, gStatus, gMsg := classifyHNAIStudioHTTPError(resp.StatusCode, rawResp)
		log.Printf("[hn-storyboard] ai-studio http error: model=%s status=%d googleStatus=%q msg=%q", model, resp.StatusCode, gStatus, gMsg)
		return "", mappedErr
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		log.Printf("[hn-storyboard] ai-studio envelope json parse failed: model=%s", model)
		return "", ErrHNStoryboardExecution
	}
	for _, cand := range parsed.Candidates {
		var combined strings.Builder
		for _, part := range cand.Content.Parts {
			if part.Thought {
				continue
			}
			if strings.TrimSpace(part.Text) != "" {
				combined.WriteString(part.Text)
			}
		}
		if text := strings.TrimSpace(combined.String()); text != "" {
			return text, nil
		}
	}
	log.Printf("[hn-storyboard] ai-studio returned empty candidates/text: model=%s candidates=%d", model, len(parsed.Candidates))
	return "", ErrHNStoryboardExecution
}
