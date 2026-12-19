package service

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

const (
	hnGoogleDefaultBaseURL     = "https://aiplatform.googleapis.com/v1beta1"
	hnGoogleDefaultGCSBaseURL  = "https://storage.googleapis.com/storage/v1/b"
	hnGoogleSubmitRespMaxBytes = 64 << 10
	hnGooglePollRespMaxBytes   = 96 << 20 // supports up to 64 MiB video encoded in base64 + JSON envelope
)

// HNGoogleProvider implements HNVideoProvider against Google's Interactions API (v1beta1),
// supporting inline video delivery (default) and optional GCS URI delivery.
type HNGoogleProvider struct {
	Config      HNGoogleConfig
	TokenSource HNGoogleTokenSource

	// Backend-only sanitized diagnostics from the most recent HTTP response (never exposed to browser).
	LastHTTPStatus     int
	LastSafeDiagnostic string

	// Test-only seams; production callers leave these zero-valued.
	baseURL     string
	gcsBaseURL  string
	timeout     time.Duration
	dialContext func(context.Context, string, string) (net.Conn, error)
	tlsConfig   *tls.Config
}

// DefaultHNGoogleProvider constructs the production Google provider from backend environment variables.
func DefaultHNGoogleProvider() *HNGoogleProvider {
	return &HNGoogleProvider{
		Config:      HNGoogleConfigFromEnv(),
		TokenSource: GCloudADCTokenSource{},
	}
}

func (p *HNGoogleProvider) Identity() string {
	return HNGoogleInteractionsIdentity
}

func (p *HNGoogleProvider) Status() HNVideoProviderStatus {
	cfgErr := p.Config.Validate()
	tokenAvail := p.TokenSource != nil && p.TokenSource.Available()
	authMode := "unconfigured"
	if p.TokenSource != nil && tokenAvail {
		authMode = p.TokenSource.AuthMode()
	}
	return HNVideoProviderStatus{
		ProviderIdentity: HNGoogleInteractionsIdentity,
		Configured:       cfgErr == nil && tokenAvail,
		AuthMode:         authMode,
		DefaultModel:     p.Config.DefaultModel,
		DeliveryMode:     p.Config.DeliveryMode,
		ProjectBound:     hnGCPProjectIDPattern.MatchString(p.Config.ProjectID),
		BucketBound:      hnGCSBucketPattern.MatchString(p.Config.OutputBucket) && !strings.Contains(p.Config.OutputBucket, ".."),
	}
}

func (p *HNGoogleProvider) httpClient(timeout time.Duration) (*http.Client, func()) {
	if timeout <= 0 {
		timeout = p.timeout
	}
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	tr := &http.Transport{
		Proxy:                  http.ProxyFromEnvironment,
		DisableKeepAlives:      true,
		DialContext:            p.dialContext,
		TLSClientConfig:        p.tlsConfig,
		TLSHandshakeTimeout:    30 * time.Second,
		ResponseHeaderTimeout:  timeout,
		MaxResponseHeaderBytes: 32 << 10,
	}
	if p.dialContext != nil || p.tlsConfig != nil {
		tr.Proxy = nil
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, tr.CloseIdleConnections
}

func (p *HNGoogleProvider) apiBaseURL() string {
	if strings.TrimSpace(p.baseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(p.baseURL), "/")
	}
	return hnGoogleDefaultBaseURL
}

func (p *HNGoogleProvider) gcsMediaBaseURL() string {
	if strings.TrimSpace(p.gcsBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(p.gcsBaseURL), "/")
	}
	return hnGoogleDefaultGCSBaseURL
}

func normalizeGoogleAspectRatio(raw string) string {
	s := strings.TrimSpace(raw)
	switch s {
	case "16:9", "1280x720", "1920x1080", "864x496", "2560x1440", "3840x2160":
		return "16:9"
	case "9:16", "720x1280", "1080x1920", "496x864", "1440x2560", "2160x3840":
		return "9:16"
	case "1:1", "1024x1024", "640x640", "960x960", "1440x1440":
		return "1:1"
	case "4:3", "752x560", "1112x834":
		return "4:3"
	case "3:4", "560x752", "834x1112":
		return "3:4"
	default:
		return "16:9"
	}
}

func normalizeGoogleResolution(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1080", "1080p", "2k":
		return "1080p"
	default:
		return "720p"
	}
}

func normalizeGoogleDuration(raw string) (string, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), "s"))
	if s == "" {
		return "5s", nil
	}
	sec, err := strconv.Atoi(s)
	if err != nil || sec < 1 || sec > 30 {
		return "", ErrHNProviderPreflight
	}
	return fmt.Sprintf("%ds", sec), nil
}

type hnGoogleInputPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

type hnGoogleVideoResponseFormat struct {
	Type        string `json:"type"`
	Delivery    string `json:"delivery"`
	GCSURI      string `json:"gcs_uri,omitempty"`
	AspectRatio string `json:"aspect_ratio,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	Duration    string `json:"duration,omitempty"`
}

type hnGoogleInteractionSubmitBody struct {
	Model          string                        `json:"model"`
	Background     bool                          `json:"background"`
	Store          bool                          `json:"store"`
	Input          []hnGoogleInputPart           `json:"input"`
	ResponseFormat []hnGoogleVideoResponseFormat `json:"response_format"`
}

func (p *HNGoogleProvider) buildSubmitBody(req HNVideoSubmitRequest) ([]byte, error) {
	g := req.Generation
	if !g.Frozen || strings.TrimSpace(g.PromptSnapshot) == "" || len(g.PromptSnapshot) > 32768 {
		return nil, ErrHNProviderPreflight
	}
	model := strings.TrimSpace(g.Model)
	if model == "" {
		model = p.Config.DefaultModel
	}
	if !hnGoogleModelPattern.MatchString(model) {
		return nil, ErrHNProviderPreflight
	}

	var params map[string]json.RawMessage
	if len(g.Parameters) > 0 {
		if err := json.Unmarshal(g.Parameters, &params); err != nil {
			return nil, ErrHNProviderPreflight
		}
	}
	paramStr := func(key string) string {
		if params == nil {
			return ""
		}
		var v *string
		if json.Unmarshal(params[key], &v) == nil && v != nil {
			return *v
		}
		return ""
	}
	duration, err := normalizeGoogleDuration(paramStr("videoSeconds"))
	if err != nil {
		return nil, err
	}
	aspect := normalizeGoogleAspectRatio(paramStr("size"))
	resolution := normalizeGoogleResolution(paramStr("vquality"))

	parts := make([]hnGoogleInputPart, 0, 1+len(req.References))
	parts = append(parts, hnGoogleInputPart{Type: "text", Text: g.PromptSnapshot})
	for _, ref := range req.References {
		parts = append(parts, hnGoogleInputPart{
			Type:     "image",
			Data:     base64.StdEncoding.EncodeToString(ref.Bytes),
			MimeType: ref.MimeType,
		})
	}

	format := hnGoogleVideoResponseFormat{
		Type:        "video",
		Delivery:    p.Config.DeliveryMode,
		AspectRatio: aspect,
		Resolution:  resolution,
		Duration:    duration,
	}
	if p.Config.DeliveryMode == HNGoogleDeliveryURI {
		format.GCSURI = fmt.Sprintf("gs://%s/hn-ai-ic/%s/%s/", p.Config.OutputBucket, g.ProjectID, g.ID)
	}

	payload := hnGoogleInteractionSubmitBody{
		Model:          model,
		Background:     true,
		Store:          true,
		Input:          parts,
		ResponseFormat: []hnGoogleVideoResponseFormat{format},
	}
	return json.Marshal(payload)
}

func (p *HNGoogleProvider) PreflightSubmit(ctx context.Context, req HNVideoSubmitRequest) error {
	if err := p.Config.Validate(); err != nil {
		return err
	}
	if p.TokenSource == nil {
		return ErrHNGoogleAuthFailed
	}
	if _, err := p.buildSubmitBody(req); err != nil {
		return err
	}
	if _, err := p.TokenSource.AccessToken(ctx); err != nil {
		return ErrHNGoogleAuthFailed
	}
	return nil
}

func (p *HNGoogleProvider) Submit(ctx context.Context, req HNVideoSubmitRequest) (SubmissionAcceptance, error) {
	if err := p.Config.Validate(); err != nil {
		return SubmissionAcceptance{}, err
	}
	if p.TokenSource == nil {
		return SubmissionAcceptance{}, ErrHNGoogleAuthFailed
	}
	body, err := p.buildSubmitBody(req)
	if err != nil {
		return SubmissionAcceptance{}, err
	}
	token, err := p.TokenSource.AccessToken(ctx)
	if err != nil {
		return SubmissionAcceptance{}, ErrHNGoogleAuthFailed
	}

	endpoint := fmt.Sprintf("%s/projects/%s/locations/%s/interactions",
		p.apiBaseURL(),
		url.PathEscape(p.Config.ProjectID),
		url.PathEscape(p.Config.Location),
	)
	submitTimeout := p.timeout
	if submitTimeout <= 0 {
		submitTimeout = 180 * time.Second
		if p.Config.DeliveryMode == HNGoogleDeliveryURI {
			submitTimeout = 90 * time.Second
		}
	}
	client, cleanup := p.httpClient(submitTimeout)
	defer cleanup()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return SubmissionAcceptance{}, ErrHNProviderPreflight
	}
	httpReq.ContentLength = int64(len(body))
	httpReq.GetBody = nil // strictly prevent automatic transport retries
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := client.Do(httpReq)
	if err != nil {
		p.LastHTTPStatus = 0
		p.LastSafeDiagnostic = "transport_error"
		return SubmissionAcceptance{}, ErrHNProviderTransient
	}
	defer resp.Body.Close()
	p.LastHTTPStatus = resp.StatusCode

	maxRespBytes := int64(hnGoogleSubmitRespMaxBytes)
	if p.Config.DeliveryMode == HNGoogleDeliveryInline &&
		(resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusAccepted) {
		maxRespBytes = int64(hnGooglePollRespMaxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRespBytes+1))
	if err != nil || int64(len(raw)) > maxRespBytes {
		p.LastSafeDiagnostic = "response_read_or_size_limit"
		return SubmissionAcceptance{}, ErrHNProviderProtocol
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		p.LastSafeDiagnostic = sanitizeGoogleErrorDiag(raw, token)
		return SubmissionAcceptance{}, ErrHNGoogleAuthFailed
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusAccepted {
		p.LastSafeDiagnostic = sanitizeGoogleErrorDiag(raw, token)
		return SubmissionAcceptance{}, ErrHNProviderTransient
	}
	p.LastSafeDiagnostic = ""
	id, err := parseGoogleInteractionID(raw)
	if err != nil {
		p.LastSafeDiagnostic = "invalid_interaction_id_shape"
		return SubmissionAcceptance{}, err
	}
	return SubmissionAcceptance{ProviderTaskID: id}, nil
}

func sanitizeGoogleErrorDiag(raw []byte, token string) string {
	var parsed struct {
		Error *struct {
			Code    int    `json:"code"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if json.Unmarshal(raw, &parsed) == nil && parsed.Error != nil {
		msg = fmt.Sprintf("code=%d status=%s message=%s", parsed.Error.Code, parsed.Error.Status, parsed.Error.Message)
	} else {
		msg = strings.TrimSpace(string(raw))
	}
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[REDACTED]")
	}
	if len(msg) > 512 {
		msg = msg[:512]
	}
	return msg
}

type hnGoogleOutputItem struct {
	Type     string `json:"type"`
	Delivery string `json:"delivery"`
	Data     string `json:"data"`
	MimeType string `json:"mime_type"`
	URI      string `json:"uri"`
}

type hnGoogleStep struct {
	Content []hnGoogleOutputItem `json:"content"`
}

type hnGoogleInteractionPayload struct {
	ID      string               `json:"id"`
	Status  string               `json:"status"`
	Output  []hnGoogleOutputItem `json:"output"`
	Outputs []hnGoogleOutputItem `json:"outputs"`
	Steps   []hnGoogleStep       `json:"steps"`
}

type hnGoogleInteractionEnvelope struct {
	hnGoogleInteractionPayload
	Interaction *hnGoogleInteractionPayload `json:"interaction"`
}

func unwrapGoogleInteraction(raw []byte) (hnGoogleInteractionPayload, error) {
	var env hnGoogleInteractionEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return hnGoogleInteractionPayload{}, ErrHNProviderProtocol
	}
	if env.Interaction != nil {
		return *env.Interaction, nil
	}
	return env.hnGoogleInteractionPayload, nil
}

func parseGoogleInteractionID(raw []byte) (string, error) {
	payload, err := unwrapGoogleInteraction(raw)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(payload.ID)
	if !hnMiniMaxSafeTaskID(id) {
		return "", ErrHNProviderProtocol
	}
	return id, nil
}

func extractGoogleVideoOutput(payload hnGoogleInteractionPayload) (inlineBytes []byte, inlineMime string, gcsURI string, err error) {
	items := make([]hnGoogleOutputItem, 0, len(payload.Output)+len(payload.Outputs))
	items = append(items, payload.Output...)
	items = append(items, payload.Outputs...)
	for _, step := range payload.Steps {
		items = append(items, step.Content...)
	}
	for _, item := range items {
		if item.Type != "" && item.Type != "video" {
			continue
		}
		if strings.TrimSpace(item.Data) != "" {
			decoded, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(item.Data))
			if decodeErr != nil {
				return nil, "", "", ErrHNProviderMedia
			}
			return decoded, strings.TrimSpace(item.MimeType), "", nil
		}
		if strings.TrimSpace(item.URI) != "" {
			return nil, "", strings.TrimSpace(item.URI), nil
		}
	}
	return nil, "", "", ErrHNProviderProtocol
}

func (p *HNGoogleProvider) Poll(ctx context.Context, binding foundation.TaskBinding) (HNVideoPollResult, error) {
	if err := p.Config.Validate(); err != nil {
		return HNVideoPollResult{}, err
	}
	if p.TokenSource == nil {
		return HNVideoPollResult{}, ErrHNGoogleAuthFailed
	}
	if !hnMiniMaxSafeTaskID(binding.ProviderTaskID) {
		return HNVideoPollResult{}, ErrHNProviderPreflight
	}
	token, err := p.TokenSource.AccessToken(ctx)
	if err != nil {
		return HNVideoPollResult{}, ErrHNGoogleAuthFailed
	}

	endpoint := fmt.Sprintf("%s/projects/%s/locations/%s/interactions/%s",
		p.apiBaseURL(),
		url.PathEscape(p.Config.ProjectID),
		url.PathEscape(p.Config.Location),
		url.PathEscape(binding.ProviderTaskID),
	)
	client, cleanup := p.httpClient(90 * time.Second)
	defer cleanup()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return HNVideoPollResult{}, ErrHNProviderPreflight
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(httpReq)
	if err != nil {
		return HNVideoPollResult{}, ErrHNProviderTransient
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return HNVideoPollResult{}, ErrHNProviderAuth
	case http.StatusNotFound:
		return HNVideoPollResult{}, ErrHNProviderNotFound
	case http.StatusTooManyRequests:
		return HNVideoPollResult{}, ErrHNProviderTransient
	default:
		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			return HNVideoPollResult{}, ErrHNProviderTransient
		}
		return HNVideoPollResult{}, ErrHNProviderProtocol
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, hnGooglePollRespMaxBytes+1))
	if err != nil {
		return HNVideoPollResult{}, ErrHNProviderTransient
	}
	if int64(len(raw)) > hnGooglePollRespMaxBytes {
		return HNVideoPollResult{}, ErrHNProviderProtocol
	}

	payload, err := unwrapGoogleInteraction(raw)
	if err != nil {
		return HNVideoPollResult{}, err
	}
	if payload.ID != "" && payload.ID != binding.ProviderTaskID {
		return HNVideoPollResult{}, ErrHNProviderProtocol
	}

	switch strings.ToLower(strings.TrimSpace(payload.Status)) {
	case "queued", "pending":
		return HNVideoPollResult{State: "queued"}, nil
	case "in_progress", "running", "processing":
		return HNVideoPollResult{State: "running"}, nil
	case "completed", "succeeded":
		inlineBytes, inlineMime, gcsURI, extractErr := extractGoogleVideoOutput(payload)
		if extractErr != nil {
			return HNVideoPollResult{}, extractErr
		}
		return HNVideoPollResult{
			State:       "succeeded",
			Terminal:    true,
			InlineVideo: inlineBytes,
			InlineMime:  inlineMime,
			GCSURI:      gcsURI,
		}, nil
	case "failed", "error":
		return HNVideoPollResult{
			State:          "failed",
			Terminal:       true,
			SafeErrorClass: "GOOGLE_INTERACTION_FAILED",
		}, nil
	case "cancelled", "canceled":
		return HNVideoPollResult{
			State:          "cancelled",
			Terminal:       true,
			SafeErrorClass: "GOOGLE_INTERACTION_CANCELLED",
		}, nil
	default:
		return HNVideoPollResult{}, ErrHNProviderProtocol
	}
}

func parseBoundGCSObject(gcsURI, expectedBucket string) (bucket, object string, err error) {
	if !strings.HasPrefix(gcsURI, "gs://") || !hnGCSBucketPattern.MatchString(expectedBucket) {
		return "", "", ErrHNProviderMedia
	}
	rest := strings.TrimPrefix(gcsURI, "gs://")
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 || slash >= len(rest)-1 {
		return "", "", ErrHNProviderMedia
	}
	bucket = rest[:slash]
	object = rest[slash+1:]
	if bucket != expectedBucket || len(object) > 1024 || strings.HasPrefix(object, "/") || strings.Contains(object, "..") || strings.ContainsAny(object, "\\?#") {
		return "", "", ErrHNProviderMedia
	}
	for i := 0; i < len(object); i++ {
		if object[i] <= 0x20 || object[i] == 0x7f {
			return "", "", ErrHNProviderMedia
		}
	}
	return bucket, object, nil
}

// FetchMedia downloads a generated video strictly from the configured GCS output bucket
// using the backend's short-lived ADC Bearer token (never exposed to browser or SQLite).
func (p *HNGoogleProvider) FetchMedia(ctx context.Context, _ foundation.TaskBinding, gcsURI string) (io.ReadCloser, int64, string, error) {
	if err := p.Config.Validate(); err != nil {
		return nil, 0, "", err
	}
	if p.Config.DeliveryMode != HNGoogleDeliveryURI || p.TokenSource == nil {
		return nil, 0, "", ErrHNProviderMedia
	}
	bucket, object, err := parseBoundGCSObject(gcsURI, p.Config.OutputBucket)
	if err != nil {
		return nil, 0, "", err
	}
	token, err := p.TokenSource.AccessToken(ctx)
	if err != nil {
		return nil, 0, "", ErrHNGoogleAuthFailed
	}

	mediaURL := fmt.Sprintf("%s/%s/o/%s?alt=media",
		p.gcsMediaBaseURL(),
		url.PathEscape(bucket),
		url.PathEscape(object),
	)
	client, cleanup := p.httpClient(90 * time.Second)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, mediaURL, nil)
	if err != nil {
		cleanup()
		return nil, 0, "", ErrHNProviderMedia
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(httpReq)
	if err != nil {
		cleanup()
		return nil, 0, "", ErrHNProviderTransient
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > HNArchiveMaxBytes {
		resp.Body.Close()
		cleanup()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, 0, "", ErrHNProviderAuth
		}
		return nil, 0, "", ErrHNProviderMedia
	}
	return &hnCleanupReadCloser{ReadCloser: resp.Body, cleanup: cleanup}, resp.ContentLength, resp.Header.Get("Content-Type"), nil
}

type hnCleanupReadCloser struct {
	io.ReadCloser
	cleanup func()
}

func (c *hnCleanupReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if c.cleanup != nil {
		c.cleanup()
	}
	return err
}
