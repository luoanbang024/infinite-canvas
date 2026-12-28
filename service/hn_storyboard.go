package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

var hnStoryboardWriteMu sync.Mutex

const (
	hnStoryboardRelDir            = "exports/storyboard"
	hnStoryboardDraftFile         = "storyboard.json"
	hnStoryboardMaxDraftBytes     = 256 << 10
	hnStoryboardMinScriptRunes    = 10
	hnStoryboardMaxScriptRunes    = 20000
	hnStoryboardMaxStyleRunes     = 300
	hnStoryboardMinShots          = 1
	hnStoryboardMaxShots          = 24
	hnStoryboardDefaultShots      = 5
	hnStoryboardMaxTitleRunes     = 80
	hnStoryboardMaxPromptRunes    = 1500
	hnStoryboardMaxCameraRunes    = 120
	hnStoryboardMaxRefHints       = 8
	hnStoryboardMinShotDuration   = 4
	hnStoryboardMaxShotDuration   = 10
	hnStoryboardDefaultShotDur    = 5
	hnStoryboardDefaultVideoModel = "gemini-omni-1.2-flash"
)

// HNStoryboardShot represents one structured, reviewable shot produced by Gemini CLI or web import.
type HNStoryboardShot struct {
	ShotIndex       int      `json:"shotIndex"`
	Title           string   `json:"title"`
	VisualPrompt    string   `json:"visualPrompt"`
	CameraMotion    string   `json:"cameraMotion,omitempty"`
	DurationSeconds int      `json:"durationSeconds"`
	SubtitleText    string   `json:"subtitleText,omitempty"`
	ReferenceHints  []string `json:"referenceHints,omitempty"`
	AppliedShotID   string   `json:"appliedShotId,omitempty"`
	AppliedGenID    string   `json:"appliedGenerationId,omitempty"`
	AppliedNodeID   string   `json:"appliedNodeId,omitempty"`
}

// HNStoryboardDraft holds the project's structured storyboard breakdown draft.
type HNStoryboardDraft struct {
	ProjectID   string             `json:"projectId"`
	Title       string             `json:"title"`
	AspectRatio string             `json:"aspectRatio"`
	StyleHint   string             `json:"styleHint,omitempty"`
	Source      string             `json:"source"`
	Model       string             `json:"model,omitempty"`
	Profile     string             `json:"profile,omitempty"`
	Shots       []HNStoryboardShot `json:"shots"`
	UpdatedAt   string             `json:"updatedAt"`
}

// HNStoryboardStatusResponse combines read-only AI Studio / Gemini CLI status with any saved project storyboard.
type HNStoryboardStatusResponse struct {
	ProjectID string             `json:"projectId"`
	AIStudio  HNAIStudioStatus   `json:"aiStudio"`
	CLI       HNGeminiCLIStatus  `json:"cli"`
	Draft     *HNStoryboardDraft `json:"draft,omitempty"`
}

// HNStoryboardBreakdownInput triggers a script-to-storyboard breakdown via AI Studio API (default) or Gemini CLI.
type HNStoryboardBreakdownInput struct {
	Provider        string `json:"provider,omitempty"`
	ScriptText      string `json:"scriptText"`
	TargetShotCount int    `json:"targetShotCount,omitempty"`
	AspectRatio     string `json:"aspectRatio,omitempty"`
	StyleHint       string `json:"styleHint,omitempty"`
	Model           string `json:"model,omitempty"`
	Profile         string `json:"profile,omitempty"`
}

// HNStoryboardImportInput parses a raw JSON storyboard pasted from Gemini web chat (zero CLI cost).
type HNStoryboardImportInput struct {
	RawJSON     string `json:"rawJson"`
	AspectRatio string `json:"aspectRatio,omitempty"`
	StyleHint   string `json:"styleHint,omitempty"`
}

// HNStoryboardApplyInput commits user-reviewed shots into HN Shots + locally frozen video Generations.
type HNStoryboardApplyInput struct {
	Title       string             `json:"title,omitempty"`
	AspectRatio string             `json:"aspectRatio,omitempty"`
	StyleHint   string             `json:"styleHint,omitempty"`
	Source      string             `json:"source,omitempty"`
	Model       string             `json:"model,omitempty"`
	Profile     string             `json:"profile,omitempty"`
	Shots       []HNStoryboardShot `json:"shots"`
}

// HNStoryboardApplyResult reports the saved storyboard and how many shots/generations were prepared locally.
type HNStoryboardApplyResult struct {
	Draft         HNStoryboardDraft `json:"draft"`
	AppliedCount  int               `json:"appliedCount"`
	PreparedCount int               `json:"preparedCount"`
}

func cleanHNStoryboardText(raw string, maxRunes int, allowNewlines bool) (string, error) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\r", ""))
	if utf8.RuneCountInString(s) > maxRunes {
		return "", ErrHNStoryboardInput
	}
	for _, r := range s {
		if r == '\n' && allowNewlines {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return "", ErrHNStoryboardInput
		}
	}
	return s, nil
}

func normalizeHNStoryboardShots(rawShots []HNStoryboardShot) ([]HNStoryboardShot, error) {
	if len(rawShots) < hnStoryboardMinShots || len(rawShots) > hnStoryboardMaxShots {
		return nil, ErrHNStoryboardInput
	}
	out := make([]HNStoryboardShot, 0, len(rawShots))
	for i, s := range rawShots {
		title, err := cleanHNStoryboardText(s.Title, hnStoryboardMaxTitleRunes, false)
		if err != nil {
			return nil, ErrHNStoryboardInput
		}
		if title == "" {
			title = fmt.Sprintf("镜头 %d", i+1)
		}
		prompt, err := cleanHNStoryboardText(s.VisualPrompt, hnStoryboardMaxPromptRunes, true)
		if err != nil || prompt == "" {
			return nil, ErrHNStoryboardInput
		}
		camera, err := cleanHNStoryboardText(s.CameraMotion, hnStoryboardMaxCameraRunes, false)
		if err != nil {
			return nil, ErrHNStoryboardInput
		}
		dur := s.DurationSeconds
		if dur == 0 {
			dur = hnStoryboardDefaultShotDur
		}
		if dur < hnStoryboardMinShotDuration {
			dur = hnStoryboardMinShotDuration
		}
		if dur > hnStoryboardMaxShotDuration {
			dur = hnStoryboardMaxShotDuration
		}
		sub, err := normalizeHNSubtitleText(s.SubtitleText)
		if err != nil {
			return nil, ErrHNStoryboardInput
		}
		var hints []string
		for _, h := range s.ReferenceHints {
			cleanHint, hintErr := cleanHNStoryboardText(h, 60, false)
			if hintErr != nil {
				return nil, ErrHNStoryboardInput
			}
			if cleanHint != "" {
				hints = append(hints, cleanHint)
				if len(hints) >= hnStoryboardMaxRefHints {
					break
				}
			}
		}
		nodeID := strings.TrimSpace(s.AppliedNodeID)
		if nodeID != "" && !validHNReferenceName(nodeID) {
			return nil, ErrHNStoryboardInput
		}
		shotID := strings.TrimSpace(s.AppliedShotID)
		if shotID != "" && !validHNReferenceName(shotID) {
			return nil, ErrHNStoryboardInput
		}
		genID := strings.TrimSpace(s.AppliedGenID)
		if genID != "" && !validHNReferenceName(genID) {
			return nil, ErrHNStoryboardInput
		}
		out = append(out, HNStoryboardShot{
			ShotIndex:       i + 1,
			Title:           title,
			VisualPrompt:    prompt,
			CameraMotion:    camera,
			DurationSeconds: dur,
			SubtitleText:    sub,
			ReferenceHints:  hints,
			AppliedShotID:   shotID,
			AppliedGenID:    genID,
			AppliedNodeID:   nodeID,
		})
	}
	return out, nil
}

func stripMarkdownCodeFence(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
	}
	return strings.TrimSpace(s)
}

func extractJSONSlice(raw string) string {
	s := strings.TrimSpace(raw)
	// First prefer an embedded markdown code fence (even if preceded by prose containing '[' or '{').
	if fenceStart := strings.Index(s, "```"); fenceStart >= 0 {
		afterFence := s[fenceStart+3:]
		if nl := strings.IndexByte(afterFence, '\n'); nl >= 0 {
			body := afterFence[nl+1:]
			if fenceEnd := strings.Index(body, "```"); fenceEnd >= 0 {
				s = strings.TrimSpace(body[:fenceEnd])
			}
		}
	} else {
		s = stripMarkdownCodeFence(s)
	}
	objStart := strings.IndexByte(s, '{')
	arrStart := strings.IndexByte(s, '[')
	switch {
	case objStart >= 0 && (arrStart < 0 || objStart < arrStart):
		if end := strings.LastIndexByte(s, '}'); end > objStart {
			return s[objStart : end+1]
		}
	case arrStart >= 0:
		if end := strings.LastIndexByte(s, ']'); end > arrStart {
			return s[arrStart : end+1]
		}
	}
	return s
}

// ParseAndValidateHNStoryboardJSON parses structured storyboard JSON from either Gemini CLI or Gemini web chat.
func ParseAndValidateHNStoryboardJSON(rawText, projectID, aspectRatio, styleHint, source, model, profile string) (HNStoryboardDraft, error) {
	cleaned := extractJSONSlice(rawText)
	if cleaned == "" || len(cleaned) > hnStoryboardMaxDraftBytes {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}

	type rawShotAlias struct {
		ShotIndex       int      `json:"shotIndex"`
		Title           string   `json:"title"`
		VisualPrompt    string   `json:"visualPrompt"`
		Prompt          string   `json:"prompt"`
		CameraMotion    string   `json:"cameraMotion"`
		Camera          string   `json:"camera"`
		DurationSeconds int      `json:"durationSeconds"`
		Duration        int      `json:"duration"`
		SubtitleText    string   `json:"subtitleText"`
		Subtitle        string   `json:"subtitle"`
		Narration       string   `json:"narration"`
		ReferenceHints  []string `json:"referenceHints"`
	}
	convert := func(list []rawShotAlias) []HNStoryboardShot {
		out := make([]HNStoryboardShot, 0, len(list))
		for i, r := range list {
			vp := strings.TrimSpace(r.VisualPrompt)
			if vp == "" {
				vp = strings.TrimSpace(r.Prompt)
			}
			cam := strings.TrimSpace(r.CameraMotion)
			if cam == "" {
				cam = strings.TrimSpace(r.Camera)
			}
			dur := r.DurationSeconds
			if dur == 0 {
				dur = r.Duration
			}
			sub := strings.TrimSpace(r.SubtitleText)
			if sub == "" {
				sub = strings.TrimSpace(r.Subtitle)
			}
			if sub == "" {
				sub = strings.TrimSpace(r.Narration)
			}
			out = append(out, HNStoryboardShot{
				ShotIndex:       i + 1,
				Title:           r.Title,
				VisualPrompt:    vp,
				CameraMotion:    cam,
				DurationSeconds: dur,
				SubtitleText:    sub,
				ReferenceHints:  r.ReferenceHints,
			})
		}
		return out
	}

	var title string
	var rawShots []rawShotAlias
	if strings.HasPrefix(cleaned, "[") {
		if err := json.Unmarshal([]byte(cleaned), &rawShots); err != nil {
			return HNStoryboardDraft{}, ErrHNStoryboardInput
		}
	} else {
		var doc struct {
			Title string         `json:"title"`
			Shots []rawShotAlias `json:"shots"`
		}
		if err := json.Unmarshal([]byte(cleaned), &doc); err != nil {
			return HNStoryboardDraft{}, ErrHNStoryboardInput
		}
		title = doc.Title
		rawShots = doc.Shots
	}

	cleanTitle, err := cleanHNStoryboardText(title, hnStoryboardMaxTitleRunes, false)
	if err != nil {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	if cleanTitle == "" {
		cleanTitle = "AI 分镜脚本"
	}
	shots, err := normalizeHNStoryboardShots(convert(rawShots))
	if err != nil {
		return HNStoryboardDraft{}, err
	}
	ratio, _, _, err := resolveHNAspectRatio(aspectRatio)
	if err != nil {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	cleanStyle, err := cleanHNStoryboardText(styleHint, hnStoryboardMaxStyleRunes, false)
	if err != nil {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}

	return HNStoryboardDraft{
		ProjectID:   projectID,
		Title:       cleanTitle,
		AspectRatio: ratio,
		StyleHint:   cleanStyle,
		Source:      source,
		Model:       model,
		Profile:     profile,
		Shots:       shots,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	}, nil
}

func readSavedHNStoryboardDraft(w *foundation.Workspace, projectID string) (*HNStoryboardDraft, bool) {
	path, err := w.Resolve(hnStoryboardRelDir + "/" + hnStoryboardDraftFile)
	if err != nil {
		return nil, false
	}
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > hnStoryboardMaxDraftBytes {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() <= 0 || finfo.Size() > hnStoryboardMaxDraftBytes || !os.SameFile(linfo, finfo) {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, hnStoryboardMaxDraftBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > hnStoryboardMaxDraftBytes {
		return nil, false
	}
	var draft HNStoryboardDraft
	if json.Unmarshal(raw, &draft) != nil || draft.ProjectID != projectID || len(draft.Shots) == 0 {
		return nil, false
	}
	if _, _, _, err := resolveHNAspectRatio(draft.AspectRatio); err != nil {
		return nil, false
	}
	normalized, err := normalizeHNStoryboardShots(draft.Shots)
	if err != nil {
		return nil, false
	}
	draft.Shots = normalized
	return &draft, true
}

func writeSavedHNStoryboardDraft(w *foundation.Workspace, draft HNStoryboardDraft) error {
	hnStoryboardWriteMu.Lock()
	defer hnStoryboardWriteMu.Unlock()

	dir, err := w.Resolve(hnStoryboardRelDir)
	if err != nil {
		return foundation.ErrPlacementIntegrity
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	dinfo, err := os.Lstat(dir)
	if err != nil || !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return foundation.ErrPlacementIntegrity
	}
	target, err := w.Resolve(hnStoryboardRelDir + "/" + hnStoryboardDraftFile)
	if err != nil {
		return foundation.ErrPlacementIntegrity
	}
	if tinfo, statErr := os.Lstat(target); statErr == nil {
		if !tinfo.Mode().IsRegular() || tinfo.Mode()&os.ModeSymlink != 0 {
			return foundation.ErrPlacementIntegrity
		}
	} else if !os.IsNotExist(statErr) {
		return foundation.ErrPlacementIntegrity
	}

	tmpFile, err := os.CreateTemp(dir, ".staging-storyboard-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	data, err := json.MarshalIndent(draft, "", "  ")
	if err != nil {
		_ = tmpFile.Close()
		return err
	}
	data = append(data, '\n')
	if err := tmpFile.Chmod(0600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// GetHNStoryboardStatus inspects AI Studio / Gemini CLI readiness and any saved storyboard draft strictly read-only.
func GetHNStoryboardStatus(root, projectID string) (HNStoryboardStatusResponse, error) {
	if !validHNReferenceName(projectID) {
		return HNStoryboardStatusResponse{}, ErrHNStoryboardInput
	}
	resp := HNStoryboardStatusResponse{
		ProjectID: projectID,
		AIStudio:  InspectHNAIStudioStatus(),
		CLI:       InspectHNGeminiCLIStatus(root),
	}
	if strings.TrimSpace(root) == "" {
		return resp, nil
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return resp, nil
		}
		if errors.Is(err, foundation.ErrPlacementInput) {
			return HNStoryboardStatusResponse{}, ErrHNStoryboardInput
		}
		return HNStoryboardStatusResponse{}, err
	}
	defer w.Close()

	if draft, ok := readSavedHNStoryboardDraft(w, projectID); ok {
		resp.Draft = draft
	}
	return resp, nil
}

func buildHNGeminiStoryboardPrompt(scriptText string, targetShotCount int, aspectRatio, styleHint string) string {
	var b strings.Builder
	b.WriteString("你是一位专业影视分镜导演与 AI 视频提示词专家。请将下方剧本拆解为可直接用于 AI 视频生成的结构化分镜 JSON。\n")
	b.WriteString("严格要求：\n")
	fmt.Fprintf(&b, "1. 拆分为 %d 个连贯镜头（画面比例 %s），每个镜头时长 4 到 8 秒（整数）。\n", targetShotCount, aspectRatio)
	if styleHint != "" {
		fmt.Fprintf(&b, "2. 视觉风格要求：%s。\n", styleHint)
	}
	b.WriteString("3. visualPrompt 请用画面感极强的具象描写（主体、景别、光影、氛围、动作细节），适合直接送入视频生成模型；cameraMotion 简洁描写运镜（如缓慢推进、航拍俯视、固定特写）；subtitleText 为该镜头对应的精炼旁白或字幕（无则空字符串）；referenceHints 列出建议绑定的角色或场景参考名数组。\n")
	b.WriteString("4. 只输出合法 UTF-8 JSON 对象，严禁输出任何解释文字或 Markdown 代码块，字段严格如下：\n")
	b.WriteString(`{"title":"短片标题","shots":[{"shotIndex":1,"title":"镜头标题","visualPrompt":"详细画面提示词","cameraMotion":"缓慢推进","durationSeconds":5,"subtitleText":"该镜头字幕或旁白","referenceHints":["主角","海边灯塔"]}]}` + "\n\n")
	b.WriteString("【用户剧本如下】\n")
	b.WriteString(scriptText)
	b.WriteString("\n")
	return b.String()
}

// BreakdownHNStoryboardWithGeminiCLI executes script-to-storyboard breakdown via AI Studio API (default)
// or local Gemini CLI, returning a strictly validated storyboard draft.
func BreakdownHNStoryboardWithGeminiCLI(ctx context.Context, root, projectID string, input HNStoryboardBreakdownInput) (HNStoryboardDraft, error) {
	if !validHNReferenceName(projectID) {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	scriptText, err := cleanHNStoryboardText(input.ScriptText, hnStoryboardMaxScriptRunes, true)
	if err != nil || utf8.RuneCountInString(scriptText) < hnStoryboardMinScriptRunes {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	targetShots := input.TargetShotCount
	if targetShots == 0 {
		targetShots = hnStoryboardDefaultShots
	}
	if targetShots < 2 || targetShots > 16 {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	aspectRatio, _, _, err := resolveHNAspectRatio(input.AspectRatio)
	if err != nil {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	styleHint, err := cleanHNStoryboardText(input.StyleHint, hnStoryboardMaxStyleRunes, false)
	if err != nil {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}

	provider := strings.TrimSpace(input.Provider)
	if provider == "" {
		provider = "ai-studio"
	}
	if provider != "ai-studio" && provider != "gemini-cli" {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}

	prompt := buildHNGeminiStoryboardPrompt(scriptText, targetShots, aspectRatio, styleHint)
	var draft HNStoryboardDraft

	if provider == "ai-studio" {
		model, err := normalizeHNAIStudioModel(input.Model)
		if err != nil {
			return HNStoryboardDraft{}, err
		}
		responseText, err := runHNAIStudioStoryboardRequest(ctx, model, prompt)
		if err != nil {
			return HNStoryboardDraft{}, err
		}
		draft, err = ParseAndValidateHNStoryboardJSON(responseText, projectID, aspectRatio, styleHint, "ai-studio", model, "")
		if err != nil {
			log.Printf("[hn-storyboard] ai-studio storyboard schema validation failed: model=%s respBytes=%d err=%v", model, len(responseText), err)
			return HNStoryboardDraft{}, ErrHNStoryboardExecution
		}
	} else {
		model, err := normalizeHNGeminiModel(input.Model)
		if err != nil {
			return HNStoryboardDraft{}, err
		}
		profile, err := normalizeHNGeminiProfile(input.Profile)
		if err != nil {
			return HNStoryboardDraft{}, err
		}
		cliBin, ok := hnResolveGeminiCLIExecutable()
		if !ok {
			return HNStoryboardDraft{}, ErrHNStoryboardUnavailable
		}
		profileHome := resolveHNGeminiProfileHome(root, profile)
		if !hasHNGeminiOAuthCreds(profileHome) {
			return HNStoryboardDraft{}, ErrHNStoryboardAuthRequired
		}
		rawOut, err := hnRunGeminiCLICommand(ctx, cliBin, profileHome, model, prompt)
		if err != nil {
			return HNStoryboardDraft{}, err
		}
		responseText, err := extractHNGeminiCLIResponseText(rawOut)
		if err != nil {
			return HNStoryboardDraft{}, err
		}
		draft, err = ParseAndValidateHNStoryboardJSON(responseText, projectID, aspectRatio, styleHint, "gemini-cli", model, profile)
		if err != nil {
			return HNStoryboardDraft{}, ErrHNStoryboardExecution
		}
	}

	// Persist draft if the project workspace already exists (read-only check; never creates a new workspace implicitly).
	if strings.TrimSpace(root) != "" {
		if w, openErr := foundation.OpenExisting(root, projectID, true); openErr == nil {
			_ = writeSavedHNStoryboardDraft(w, draft)
			w.Close()
		}
	}
	return draft, nil
}

// ImportHNStoryboardJSON validates a storyboard JSON pasted from Gemini web chat without running any external CLI.
func ImportHNStoryboardJSON(root, projectID string, input HNStoryboardImportInput) (HNStoryboardDraft, error) {
	if !validHNReferenceName(projectID) {
		return HNStoryboardDraft{}, ErrHNStoryboardInput
	}
	draft, err := ParseAndValidateHNStoryboardJSON(input.RawJSON, projectID, input.AspectRatio, input.StyleHint, "manual-import", "", "")
	if err != nil {
		return HNStoryboardDraft{}, err
	}
	if strings.TrimSpace(root) != "" {
		if w, openErr := foundation.OpenExisting(root, projectID, true); openErr == nil {
			_ = writeSavedHNStoryboardDraft(w, draft)
			w.Close()
		}
	}
	return draft, nil
}

// ApplyHNStoryboardToProject batch-ensures HN Shots and prepares locally frozen video Generations
// (zero cloud video generation POSTs) and saves the storyboard draft for subtitle prefill.
func ApplyHNStoryboardToProject(root, projectID string, input HNStoryboardApplyInput) (HNStoryboardApplyResult, error) {
	if !validHNReferenceName(projectID) || strings.TrimSpace(root) == "" {
		return HNStoryboardApplyResult{}, ErrHNStoryboardInput
	}
	ratio, _, _, err := resolveHNAspectRatio(input.AspectRatio)
	if err != nil {
		return HNStoryboardApplyResult{}, ErrHNStoryboardInput
	}
	cleanTitle, err := cleanHNStoryboardText(input.Title, hnStoryboardMaxTitleRunes, false)
	if err != nil {
		return HNStoryboardApplyResult{}, ErrHNStoryboardInput
	}
	if cleanTitle == "" {
		cleanTitle = "AI 分镜脚本"
	}
	cleanStyle, err := cleanHNStoryboardText(input.StyleHint, hnStoryboardMaxStyleRunes, false)
	if err != nil {
		return HNStoryboardApplyResult{}, ErrHNStoryboardInput
	}
	source := strings.TrimSpace(input.Source)
	if source != "ai-studio" && source != "gemini-cli" && source != "manual-import" {
		source = "manual-import"
	}
	model := strings.TrimSpace(input.Model)
	if model != "" {
		if source == "ai-studio" {
			if model, err = normalizeHNAIStudioModel(model); err != nil {
				return HNStoryboardApplyResult{}, err
			}
		} else {
			if model, err = normalizeHNGeminiModel(model); err != nil {
				return HNStoryboardApplyResult{}, err
			}
		}
	}
	profile := strings.TrimSpace(input.Profile)
	if profile != "" {
		if profile, err = normalizeHNGeminiProfile(profile); err != nil {
			return HNStoryboardApplyResult{}, err
		}
	}

	shots, err := normalizeHNStoryboardShots(input.Shots)
	if err != nil {
		return HNStoryboardApplyResult{}, err
	}

	// Pre-validate every shot's title, prompt, and nodeID uniqueness before any write so
	// unsafe text or oversized titles fail atomically with 400 (zero partial commits).
	usedNodeIDs := make(map[string]bool, len(shots))
	preparedPrompts := make([]string, len(shots))
	for i := range shots {
		if !validHNShotText(shots[i].Title, 256) {
			return HNStoryboardApplyResult{}, ErrHNStoryboardInput
		}
		fullPrompt := shots[i].VisualPrompt
		if shots[i].CameraMotion != "" {
			fullPrompt = fullPrompt + " | 运镜: " + shots[i].CameraMotion
		}
		if hnUnsafeText.MatchString(fullPrompt) {
			return HNStoryboardApplyResult{}, ErrHNStoryboardInput
		}
		preparedPrompts[i] = fullPrompt
		if shots[i].AppliedNodeID != "" {
			if usedNodeIDs[shots[i].AppliedNodeID] {
				return HNStoryboardApplyResult{}, ErrHNStoryboardInput
			}
			usedNodeIDs[shots[i].AppliedNodeID] = true
		}
	}

	if wExisting, openErr := foundation.OpenExisting(root, projectID, true); openErr == nil {
		if shotRows, listErr := wExisting.List("shots"); listErr == nil {
			for _, raw := range shotRows {
				var s foundation.Shot
				if json.Unmarshal(raw, &s) == nil && s.ProjectID == projectID && s.SourceNodeID != "" {
					usedNodeIDs[s.SourceNodeID] = true
				}
			}
		}
		wExisting.Close()
	}

	allocateNodeID := func() string {
		for {
			candidate := "sb-shot-" + uuid.NewString()[:8]
			if !usedNodeIDs[candidate] {
				usedNodeIDs[candidate] = true
				return candidate
			}
		}
	}

	appliedCount := 0
	preparedCount := 0
	for i := range shots {
		nodeID := shots[i].AppliedNodeID
		if nodeID == "" {
			nodeID = allocateNodeID()
		}
		shotRec, err := EnsureShotForSourceNode(root, projectID, nodeID, shots[i].Title)
		if err != nil {
			if errors.Is(err, ErrHNShotInput) {
				return HNStoryboardApplyResult{}, ErrHNStoryboardInput
			}
			return HNStoryboardApplyResult{}, err
		}
		shots[i].AppliedNodeID = nodeID
		shots[i].AppliedShotID = shotRec.ShotID
		appliedCount++

		paramsJSON, err := json.Marshal(map[string]string{
			"size":         ratio,
			"videoSeconds": fmt.Sprintf("%d", shots[i].DurationSeconds),
			"vquality":     "720p",
		})
		if err != nil {
			return HNStoryboardApplyResult{}, err
		}
		genRec, err := PrepareLocalGeneration(root, projectID, HNGenerationPrepareInput{
			NodeID:         nodeID,
			ShotID:         shotRec.ShotID,
			PromptSnapshot: preparedPrompts[i],
			Model:          hnStoryboardDefaultVideoModel,
			Parameters:     paramsJSON,
			SourceBaseline: HNGenerationSourceBaseline,
		})
		if err != nil {
			if errors.Is(err, ErrHNGenerationInput) {
				return HNStoryboardApplyResult{}, ErrHNStoryboardInput
			}
			return HNStoryboardApplyResult{}, err
		}
		shots[i].AppliedGenID = genRec.GenerationID
		preparedCount++
	}

	draft := HNStoryboardDraft{
		ProjectID:   projectID,
		Title:       cleanTitle,
		AspectRatio: ratio,
		StyleHint:   cleanStyle,
		Source:      source,
		Model:       model,
		Profile:     profile,
		Shots:       shots,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	}

	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		return HNStoryboardApplyResult{}, err
	}
	defer w.Close()
	if err := writeSavedHNStoryboardDraft(w, draft); err != nil {
		return HNStoryboardApplyResult{}, err
	}
	return HNStoryboardApplyResult{
		Draft:         draft,
		AppliedCount:  appliedCount,
		PreparedCount: preparedCount,
	}, nil
}
