package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

var (
	// ErrHNHandoffInput indicates an invalid projectId, handoffId, aspectRatio, or draftName.
	ErrHNHandoffInput = errors.New("HN_HANDOFF_INPUT")
	// ErrHNHandoffNotFound indicates a missing project, handoff, or rough-cut preview.
	ErrHNHandoffNotFound = errors.New("HN_HANDOFF_NOT_FOUND")
	// ErrHNHandoffEmptySequence indicates main sequence has 0 items or references a missing archived clip.
	ErrHNHandoffEmptySequence = errors.New("HN_HANDOFF_EMPTY_SEQUENCE")
)

const (
	hnJianyingDraftsRelDir      = "exports/jianying-drafts"
	hnHandoffManifestFile       = "handoff-manifest.json"
	hnHandoffDraftContentFile   = "draft_content.json"
	hnHandoffDraftMetaFile      = "draft_meta_info.json"
	hnHandoffRoughCutFile       = "rough-cut-preview.mp4"
	hnHandoffConcatListFile     = "concat.txt"
	hnHandoffStagingPrefix      = ".staging-"
	hnHandoffMaxManifestBytes   = 256 << 10
	hnHandoffMaxFCPXMLBytes     = 4 << 20
	hnHandoffMaxSubtitlesBytes  = 2 << 20
	hnHandoffMaxRoughCutBytes   = 512 << 20
	hnHandoffFFmpegTimeout      = 60 * time.Second
	hnHandoffMaxCmdDirLen       = 220
	hnHandoffDefaultDraftName   = "HN短片草稿"
	hnHandoffDefaultAspectRatio = "16:9"
	hnHandoffFallbackClipMicros = int64(5_000_000)
)

var hnHandoffSafeClipFile = regexp.MustCompile(`^[0-9]{3}_[A-Za-z0-9][A-Za-z0-9_-]{0,127}\.(mp4|webm)$`)

// Testable seam for locating ffmpeg on the host PATH.
var hnResolveFFmpegExecutable = func() (string, bool) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil || strings.TrimSpace(path) == "" {
		return "", false
	}
	return path, true
}

// HNHandoffSummary contains only project-relative paths and non-secret metadata.
type HNHandoffSummary struct {
	HandoffID                 string  `json:"handoffId"`
	ProjectID                 string  `json:"projectId"`
	DraftName                 string  `json:"draftName"`
	AspectRatio               string  `json:"aspectRatio"`
	FPS                       int     `json:"fps,omitempty"`
	ItemCount                 int     `json:"itemCount"`
	TotalDurationSeconds      float64 `json:"totalDurationSeconds"`
	DurationEstimated         bool    `json:"durationEstimated"`
	DraftRelativePath         string  `json:"draftRelativePath"`
	DraftContentRelativePath  string  `json:"draftContentRelativePath"`
	DraftMetaRelativePath     string  `json:"draftMetaRelativePath"`
	FCPXMLRelativePath        string  `json:"fcpxmlRelativePath,omitempty"`
	SubtitlesRelativePath     string  `json:"subtitlesRelativePath,omitempty"`
	FineCutApplied            bool    `json:"fineCutApplied,omitempty"`
	TransitionType            string  `json:"transitionType,omitempty"`
	TransitionDurationSeconds float64 `json:"transitionDurationSeconds,omitempty"`
	SubtitleCount             int     `json:"subtitleCount,omitempty"`
	BurnSubtitles             bool    `json:"burnSubtitles,omitempty"`
	HasBGM                    bool    `json:"hasBgm,omitempty"`
	HasVoiceover              bool    `json:"hasVoiceover,omitempty"`
	RoughCutGenerated         bool    `json:"roughCutGenerated"`
	RoughCutRelativePath      string  `json:"roughCutRelativePath,omitempty"`
	RoughCutByteLength        int64   `json:"roughCutByteLength,omitempty"`
	RoughCutSHA256            string  `json:"roughCutSha256,omitempty"`
	RoughCutNote              string  `json:"roughCutNote,omitempty"`
	CreatedAt                 string  `json:"createdAt"`
}

// HNHandoffListResponse reports ffmpeg availability and all published handoffs for a project.
type HNHandoffListResponse struct {
	ProjectID       string             `json:"projectId"`
	FFmpegAvailable bool               `json:"ffmpegAvailable"`
	Handoffs        []HNHandoffSummary `json:"handoffs"`
}

// HNCreateJianyingDraftInput carries validated options for creating a DaVinci FCPXML 1.9 +
// FFmpeg fine-cut + legacy Jianying 5.9 plaintext handoff package.
type HNCreateJianyingDraftInput struct {
	DraftName       string               `json:"draftName"`
	AspectRatio     string               `json:"aspectRatio"`
	FPS             int                  `json:"fps,omitempty"`
	IncludeRoughCut bool                 `json:"includeRoughCut"`
	Clips           []HNHandoffClipEdit  `json:"clips,omitempty"`
	Transition      *HNHandoffTransition `json:"transition,omitempty"`
	BurnSubtitles   bool                 `json:"burnSubtitles,omitempty"`
	AudioMix        *HNHandoffAudioMix   `json:"audioMix,omitempty"`
}

type hnJianyingCanvasConfig struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Ratio  string `json:"ratio"`
}

type hnJianyingVideoMaterial struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Duration     int64  `json:"duration"`
	Type         string `json:"type"`
	MaterialName string `json:"material_name"`
}

type hnJianyingMaterials struct {
	Videos []hnJianyingVideoMaterial `json:"videos"`
	Audios []any                     `json:"audios"`
	Texts  []any                     `json:"texts"`
}

type hnJianyingTimeRange struct {
	Start    int64 `json:"start"`
	Duration int64 `json:"duration"`
}

type hnJianyingSegment struct {
	ID              string              `json:"id"`
	MaterialID      string              `json:"material_id"`
	TargetTimerange hnJianyingTimeRange `json:"target_timerange"`
	SourceTimerange hnJianyingTimeRange `json:"source_timerange"`
	Speed           float64             `json:"speed"`
}

type hnJianyingTrack struct {
	ID       string              `json:"id"`
	Type     string              `json:"type"`
	Segments []hnJianyingSegment `json:"segments"`
}

type hnJianyingDraftContent struct {
	CanvasConfig hnJianyingCanvasConfig `json:"canvas_config"`
	Duration     int64                  `json:"duration"`
	FPS          int                    `json:"fps"`
	Materials    hnJianyingMaterials    `json:"materials"`
	Tracks       []hnJianyingTrack      `json:"tracks"`
}

type hnJianyingDraftMetaInfo struct {
	DraftID             string `json:"draft_id"`
	DraftName           string `json:"draft_name"`
	DraftCover          string `json:"draft_cover"`
	TmDraftCreate       int64  `json:"tm_draft_create"`
	TmDraftModified     int64  `json:"tm_draft_modified"`
	CloudDraftCoverPath string `json:"cloud_draft_cover_path"`
}

func normalizeHNDraftName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return hnHandoffDefaultDraftName, nil
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", ErrHNHandoffInput
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", ErrHNHandoffInput
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			return "", ErrHNHandoffInput
		}
	}
	return name, nil
}

func resolveHNAspectRatio(raw string) (ratio string, width, height int, err error) {
	ratio = strings.TrimSpace(raw)
	if ratio == "" {
		ratio = hnHandoffDefaultAspectRatio
	}
	switch ratio {
	case "16:9":
		return "16:9", 1920, 1080, nil
	case "9:16":
		return "9:16", 1080, 1920, nil
	case "1:1":
		return "1:1", 1080, 1080, nil
	default:
		return "", 0, 0, ErrHNHandoffInput
	}
}

func hnVideoExtForMime(mimeType string) (string, bool) {
	switch mimeType {
	case "video/mp4":
		return ".mp4", true
	case "video/webm":
		return ".webm", true
	default:
		return "", false
	}
}

func writeHNJSONFile(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0600)
}

func readHNHandoffManifest(path, expectedProjectID, expectedHandoffID string) (HNHandoffSummary, bool) {
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > hnHandoffMaxManifestBytes {
		return HNHandoffSummary{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return HNHandoffSummary{}, false
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() <= 0 || finfo.Size() > hnHandoffMaxManifestBytes || !os.SameFile(linfo, finfo) {
		return HNHandoffSummary{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, hnHandoffMaxManifestBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > hnHandoffMaxManifestBytes {
		return HNHandoffSummary{}, false
	}
	var m HNHandoffSummary
	if json.Unmarshal(raw, &m) != nil {
		return HNHandoffSummary{}, false
	}
	if m.ProjectID != expectedProjectID || m.HandoffID != expectedHandoffID || !validHNReferenceName(m.HandoffID) {
		return HNHandoffSummary{}, false
	}
	switch m.AspectRatio {
	case "16:9", "9:16", "1:1":
	default:
		return HNHandoffSummary{}, false
	}
	if strings.TrimSpace(m.DraftRelativePath) == "" || m.ItemCount < 0 ||
		math.IsNaN(m.TotalDurationSeconds) || math.IsInf(m.TotalDurationSeconds, 0) || m.TotalDurationSeconds < 0 {
		return HNHandoffSummary{}, false
	}
	return m, true
}

// ListHNHandoffs returns all published Jianying draft handoffs for a project strictly read-only.
// Never creates directories or reconciles SUBMITTING generations.
func ListHNHandoffs(root, projectID string) (HNHandoffListResponse, error) {
	if !validHNReferenceName(projectID) {
		return HNHandoffListResponse{}, ErrHNHandoffInput
	}
	_, ffmpegOK := hnResolveFFmpegExecutable()
	empty := HNHandoffListResponse{
		ProjectID:       projectID,
		FFmpegAvailable: ffmpegOK,
		Handoffs:        []HNHandoffSummary{},
	}
	if strings.TrimSpace(root) == "" {
		return empty, nil
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return empty, nil
		}
		if errors.Is(err, foundation.ErrPlacementInput) {
			return HNHandoffListResponse{}, ErrHNHandoffInput
		}
		return HNHandoffListResponse{}, err
	}
	defer w.Close()

	draftsDir, err := w.Resolve(hnJianyingDraftsRelDir)
	if err != nil {
		return empty, nil
	}
	dinfo, err := os.Lstat(draftsDir)
	if err != nil || !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return empty, nil
	}
	entries, err := os.ReadDir(draftsDir)
	if err != nil {
		return empty, nil
	}

	out := empty
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, hnHandoffStagingPrefix) || !validHNReferenceName(name) {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		subDir := filepath.Join(draftsDir, name)
		sinfo, err := os.Lstat(subDir)
		if err != nil || !sinfo.IsDir() || sinfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		manifestPath, err := w.Resolve(hnJianyingDraftsRelDir + "/" + name + "/" + hnHandoffManifestFile)
		if err != nil {
			continue
		}
		if m, ok := readHNHandoffManifest(manifestPath, projectID, name); ok {
			out.Handoffs = append(out.Handoffs, m)
		}
	}

	sort.Slice(out.Handoffs, func(i, j int) bool {
		if out.Handoffs[i].CreatedAt != out.Handoffs[j].CreatedAt {
			return out.Handoffs[i].CreatedAt > out.Handoffs[j].CreatedAt
		}
		return out.Handoffs[i].HandoffID < out.Handoffs[j].HandoffID
	})
	return out, nil
}

func copyVerifiedHNClip(w *foundation.Workspace, relPath string, expectedSize int64, expectedSHA256, dstPath string) error {
	src, actualSize, _, err := openVerifiedHNMediaFile(w, relPath, expectedSize)
	if err != nil {
		return ErrHNHandoffEmptySequence
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dst, hasher), io.LimitReader(src, actualSize+1))
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return copyErr
	}
	if syncErr != nil {
		_ = os.Remove(dstPath)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return closeErr
	}
	if written != expectedSize || hex.EncodeToString(hasher.Sum(nil)) != strings.ToLower(expectedSHA256) {
		_ = os.Remove(dstPath)
		return ErrHNHandoffEmptySequence
	}
	return nil
}

func inspectHNRoughCutFile(path string) (size int64, sha256Hex string, ok bool) {
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > hnHandoffMaxRoughCutBytes {
		return 0, "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, "", false
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() <= 0 || finfo.Size() > hnHandoffMaxRoughCutBytes || !os.SameFile(linfo, finfo) {
		return 0, "", false
	}
	hasher := sha256.New()
	written, err := io.Copy(hasher, io.LimitReader(f, hnHandoffMaxRoughCutBytes+1))
	if err != nil || written <= 0 || written != finfo.Size() {
		return 0, "", false
	}
	return written, hex.EncodeToString(hasher.Sum(nil)), true
}

func runHNFFmpegConcat(ctx context.Context, ffmpegBin, stagingDir string, args []string) error {
	cmd := exec.CommandContext(ctx, ffmpegBin, args...)
	cmd.Dir = stagingDir
	cmd.Stdin = bytes.NewReader(nil)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

func stageShortFFmpegWorkDir(stagingDir string, clipFileNames []string) (workDir string, cleanup func(), err error) {
	tmpDir, err := os.MkdirTemp("", "hn-rc-*")
	if err != nil {
		return "", nil, err
	}
	cleanup = func() { _ = os.RemoveAll(tmpDir) }
	mediaDir := filepath.Join(tmpDir, "media")
	if err := os.Mkdir(mediaDir, 0700); err != nil {
		cleanup()
		return "", nil, err
	}
	for _, clip := range clipFileNames {
		src := filepath.Join(stagingDir, "media", clip)
		dst := filepath.Join(mediaDir, clip)
		if linkErr := os.Link(src, dst); linkErr != nil {
			in, openErr := os.Open(src)
			if openErr != nil {
				cleanup()
				return "", nil, openErr
			}
			out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
			if createErr != nil {
				in.Close()
				cleanup()
				return "", nil, createErr
			}
			_, copyErr := io.Copy(out, in)
			in.Close()
			closeErr := out.Close()
			if copyErr != nil || closeErr != nil {
				cleanup()
				if copyErr != nil {
					return "", nil, copyErr
				}
				return "", nil, closeErr
			}
		}
	}
	return tmpDir, cleanup, nil
}

func copyFileBounded(srcPath, dstPath string, limit int64) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(in, limit+1))
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || written <= 0 || written > limit {
		_ = os.Remove(dstPath)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		if closeErr != nil {
			return closeErr
		}
		return errors.New("rough cut copy size invalid")
	}
	return nil
}

func generateHNRoughCut(ctx context.Context, ffmpegBin, stagingDir string, clipFileNames []string) (size int64, sha256Hex string, note string, ok bool) {
	for _, clip := range clipFileNames {
		if !hnHandoffSafeClipFile.MatchString(clip) {
			return 0, "", "FFMPEG_CONCAT_FAILED", false
		}
	}

	workDir := stagingDir
	outPath := filepath.Join(stagingDir, hnHandoffRoughCutFile)
	useShortWorkDir := len(stagingDir) > hnHandoffMaxCmdDirLen
	if useShortWorkDir {
		shortDir, cleanup, err := stageShortFFmpegWorkDir(stagingDir, clipFileNames)
		if err != nil {
			return 0, "", "FFMPEG_CONCAT_FAILED", false
		}
		defer cleanup()
		workDir = shortDir
	}

	concatPath := filepath.Join(workDir, hnHandoffConcatListFile)
	workOutPath := filepath.Join(workDir, hnHandoffRoughCutFile)
	var listBuf strings.Builder
	for _, clip := range clipFileNames {
		listBuf.WriteString("file 'media/")
		listBuf.WriteString(clip)
		listBuf.WriteString("'\n")
	}
	if err := os.WriteFile(concatPath, []byte(listBuf.String()), 0600); err != nil {
		return 0, "", "FFMPEG_CONCAT_FAILED", false
	}
	defer func() {
		_ = os.Remove(concatPath)
	}()

	runCtx, cancel := context.WithTimeout(ctx, hnHandoffFFmpegTimeout)
	defer cancel()

	finishOutput := func() (int64, string, bool) {
		if useShortWorkDir {
			if _, _, valid := inspectHNRoughCutFile(workOutPath); !valid {
				return 0, "", false
			}
			if err := copyFileBounded(workOutPath, outPath, hnHandoffMaxRoughCutBytes); err != nil {
				return 0, "", false
			}
		}
		return inspectHNRoughCutFile(outPath)
	}

	copyArgs := []string{
		"-y", "-f", "concat", "-safe", "1", "-i", hnHandoffConcatListFile,
		"-c", "copy", "-movflags", "+faststart", hnHandoffRoughCutFile,
	}
	if err := runHNFFmpegConcat(runCtx, ffmpegBin, workDir, copyArgs); err == nil {
		if s, sum, valid := finishOutput(); valid {
			return s, sum, "", true
		}
	}
	_ = os.Remove(workOutPath)
	_ = os.Remove(outPath)

	reencodeArgs := []string{
		"-y", "-f", "concat", "-safe", "1", "-i", hnHandoffConcatListFile,
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", hnHandoffRoughCutFile,
	}
	if err := runHNFFmpegConcat(runCtx, ffmpegBin, workDir, reencodeArgs); err == nil {
		if s, sum, valid := finishOutput(); valid {
			return s, sum, "", true
		}
	}
	_ = os.Remove(workOutPath)
	_ = os.Remove(outPath)
	return 0, "", "FFMPEG_CONCAT_FAILED", false
}

// CreateHNJianyingDraft reads the main sequence strictly read-only, stages a verified
// handoff package (FCPXML 1.9 for DaVinci Resolve, optional SRT subtitles, legacy Jianying 5.9
// plaintext draft, and optional FFmpeg rough-cut/fine-cut preview MP4) under
// exports/jianying-drafts/<handoffId>, and publishes atomically without touching exports/commands-v1/.
func CreateHNJianyingDraft(ctx context.Context, root, projectID string, input HNCreateJianyingDraftInput) (HNHandoffSummary, error) {
	if !validHNReferenceName(projectID) {
		return HNHandoffSummary{}, ErrHNHandoffInput
	}
	draftName, err := normalizeHNDraftName(input.DraftName)
	if err != nil {
		return HNHandoffSummary{}, err
	}
	aspectRatio, width, height, err := resolveHNAspectRatio(input.AspectRatio)
	if err != nil {
		return HNHandoffSummary{}, err
	}
	fps, err := normalizeHNFPS(input.FPS)
	if err != nil {
		return HNHandoffSummary{}, err
	}
	transType, transDur, err := normalizeHNTransition(input.Transition)
	if err != nil {
		return HNHandoffSummary{}, err
	}

	origVol := 1.0
	var bgmAudioID, voAudioID string
	bgmVol := hnHandoffDefaultBGMVolume
	bgmLoop := true
	bgmFadeOut := hnHandoffDefaultBGMFadeOut
	voVol := 1.0
	voOffset := 0.0
	if input.AudioMix != nil {
		if origVol, err = validateHNVolume(input.AudioMix.OriginalVolume, 1.0); err != nil {
			return HNHandoffSummary{}, err
		}
		bgmAudioID = strings.TrimSpace(input.AudioMix.BgmAudioID)
		if bgmAudioID != "" && !validHNReferenceName(bgmAudioID) {
			return HNHandoffSummary{}, ErrHNHandoffInput
		}
		if bgmVol, err = validateHNVolume(input.AudioMix.BgmVolume, hnHandoffDefaultBGMVolume); err != nil {
			return HNHandoffSummary{}, err
		}
		if input.AudioMix.BgmLoop != nil {
			bgmLoop = *input.AudioMix.BgmLoop
		}
		if input.AudioMix.BgmFadeOutSeconds != nil {
			f := *input.AudioMix.BgmFadeOutSeconds
			if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 10 {
				return HNHandoffSummary{}, ErrHNHandoffInput
			}
			bgmFadeOut = math.Round(f*1000) / 1000
		}
		voAudioID = strings.TrimSpace(input.AudioMix.VoiceoverAudioID)
		if voAudioID != "" && !validHNReferenceName(voAudioID) {
			return HNHandoffSummary{}, ErrHNHandoffInput
		}
		if voVol, err = validateHNVolume(input.AudioMix.VoiceoverVolume, 1.0); err != nil {
			return HNHandoffSummary{}, err
		}
		if input.AudioMix.VoiceoverOffsetSeconds != nil {
			off := *input.AudioMix.VoiceoverOffsetSeconds
			if math.IsNaN(off) || math.IsInf(off, 0) || off < 0 || off > 36000 {
				return HNHandoffSummary{}, ErrHNHandoffInput
			}
			voOffset = math.Round(off*1000) / 1000
		}
	}

	if strings.TrimSpace(root) == "" {
		return HNHandoffSummary{}, ErrHNHandoffNotFound
	}

	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return HNHandoffSummary{}, ErrHNHandoffNotFound
		}
		if errors.Is(err, foundation.ErrPlacementInput) {
			return HNHandoffSummary{}, ErrHNHandoffInput
		}
		return HNHandoffSummary{}, err
	}
	defer w.Close()

	seqRows, err := w.List("sequence_items")
	if err != nil {
		return HNHandoffSummary{}, err
	}
	items := make([]foundation.SequenceItem, 0, len(seqRows))
	seqByID := make(map[string]bool, len(seqRows))
	for _, raw := range seqRows {
		var item foundation.SequenceItem
		if json.Unmarshal(raw, &item) != nil || item.ProjectID != projectID || item.SequenceID != "main" {
			continue
		}
		items = append(items, item)
		seqByID[item.ID] = true
	}
	if len(items) == 0 {
		return HNHandoffSummary{}, ErrHNHandoffEmptySequence
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].OrderIndex != items[j].OrderIndex {
			return items[i].OrderIndex < items[j].OrderIndex
		}
		return items[i].ID < items[j].ID
	})

	clipEditsByItem := make(map[string]HNHandoffClipEdit, len(input.Clips))
	for _, ce := range input.Clips {
		id := strings.TrimSpace(ce.SequenceItemID)
		if id == "" || !seqByID[id] {
			return HNHandoffSummary{}, ErrHNHandoffInput
		}
		if _, dup := clipEditsByItem[id]; dup {
			return HNHandoffSummary{}, ErrHNHandoffInput
		}
		clipEditsByItem[id] = ce
	}

	shotLabels := make(map[string]string)
	if shotRows, shotErr := w.List("shots"); shotErr == nil {
		for _, raw := range shotRows {
			var s foundation.Shot
			if json.Unmarshal(raw, &s) == nil && s.ProjectID == projectID {
				shotLabels[s.ID] = s.Label
			}
		}
	}

	resultRows, err := w.List("results")
	if err != nil {
		return HNHandoffSummary{}, err
	}
	resultsByID := make(map[string]foundation.Result, len(resultRows))
	for _, raw := range resultRows {
		var res foundation.Result
		if json.Unmarshal(raw, &res) == nil && res.ProjectID == projectID {
			resultsByID[res.ID] = res
		}
	}

	jobRows, err := w.List("archive_jobs")
	if err != nil {
		return HNHandoffSummary{}, err
	}
	jobsByID := make(map[string]foundation.ArchiveJob, len(jobRows))
	for _, raw := range jobRows {
		var job foundation.ArchiveJob
		if json.Unmarshal(raw, &job) == nil && job.ProjectID == projectID {
			jobsByID[job.ID] = job
		}
	}

	type resolvedClip struct {
		item   foundation.SequenceItem
		result foundation.Result
		ext    string
	}
	clips := make([]resolvedClip, 0, len(items))
	for _, item := range items {
		res, ok := resultsByID[item.ResultID]
		if !ok || !validHNReferenceName(res.ID) || res.ProjectID != projectID || res.Status != "ARCHIVED" || res.ArchivedRelativePath == "" || res.ByteLength <= 0 || !hnHash.MatchString(res.SHA256) {
			return HNHandoffSummary{}, ErrHNHandoffEmptySequence
		}
		job, ok := jobsByID[res.ArchiveJobID]
		if !ok || job.ProjectID != projectID || job.ResultID != res.ID || job.Status != "ARCHIVED" {
			return HNHandoffSummary{}, ErrHNHandoffEmptySequence
		}
		ext, ok := hnVideoExtForMime(job.ExpectedMime)
		if !ok {
			return HNHandoffSummary{}, ErrHNHandoffEmptySequence
		}
		clips = append(clips, resolvedClip{item: item, result: res, ext: ext})
	}

	// Pre-validate per-clip trims, subtitles, and timeline transitions before staging files.
	durationEstimated := false
	resolvedPlanClips := make([]hnResolvedFineCutClip, 0, len(clips))
	anyTrimApplied := false
	for idx, clip := range clips {
		clipFileName := fmt.Sprintf("%03d_%s%s", idx+1, clip.result.ID, clip.ext)
		sourceDur := float64(hnHandoffFallbackClipMicros) / 1_000_000
		if clip.result.DurationSeconds != nil && !math.IsNaN(*clip.result.DurationSeconds) && !math.IsInf(*clip.result.DurationSeconds, 0) && *clip.result.DurationSeconds > 0 {
			rounded := math.Round(*clip.result.DurationSeconds*1000) / 1000
			if rounded > 0 {
				sourceDur = rounded
			} else {
				durationEstimated = true
			}
		} else {
			durationEstimated = true
		}

		trimIn := 0.0
		trimOut := sourceDur
		subtitleText := ""
		trimApplied := false
		if edit, ok := clipEditsByItem[clip.item.ID]; ok {
			if edit.TrimInSeconds != nil {
				v := *edit.TrimInSeconds
				if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v >= sourceDur {
					return HNHandoffSummary{}, ErrHNHandoffInput
				}
				trimIn = math.Round(v*1000) / 1000
			}
			if edit.TrimOutSeconds != nil {
				v := *edit.TrimOutSeconds
				if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > sourceDur+0.05 {
					return HNHandoffSummary{}, ErrHNHandoffInput
				}
				if v > sourceDur {
					v = sourceDur
				}
				trimOut = math.Round(v*1000) / 1000
			}
			if trimOut-trimIn < hnHandoffMinClipDurSec-0.001 {
				return HNHandoffSummary{}, ErrHNHandoffInput
			}
			if trimIn > 0.001 || (sourceDur-trimOut) > 0.001 {
				trimApplied = true
				anyTrimApplied = true
			}
			sub, subErr := normalizeHNSubtitleText(edit.SubtitleText)
			if subErr != nil {
				return HNHandoffSummary{}, subErr
			}
			subtitleText = sub
		}

		label := strings.TrimSpace(shotLabels[clip.item.ShotID])
		if label == "" {
			label = fmt.Sprintf("镜%d", idx+1)
		}
		resolvedPlanClips = append(resolvedPlanClips, hnResolvedFineCutClip{
			SequenceItemID: clip.item.ID,
			ResultID:       clip.result.ID,
			ShotID:         clip.item.ShotID,
			ShotLabel:      label,
			ClipFileName:   clipFileName,
			SourceDuration: sourceDur,
			TrimIn:         trimIn,
			TrimOut:        trimOut,
			EffectiveDur:   math.Round((trimOut-trimIn)*1000) / 1000,
			HasAudio:       true,
			SubtitleText:   subtitleText,
			TrimApplied:    trimApplied,
		})
	}

	layoutClips, subtitleCues, totalDurationSec, err := computeHNTimelineLayout(resolvedPlanClips, transType, transDur)
	if err != nil {
		return HNHandoffSummary{}, err
	}
	if voAudioID != "" && voOffset >= totalDurationSec-0.05 {
		return HNHandoffSummary{}, ErrHNHandoffInput
	}

	if bgmAudioID != "" {
		if _, _, err := resolveHNAudioAssetVerified(w, projectID, bgmAudioID); err != nil {
			return HNHandoffSummary{}, err
		}
	}
	if voAudioID != "" {
		if _, _, err := resolveHNAudioAssetVerified(w, projectID, voAudioID); err != nil {
			return HNHandoffSummary{}, err
		}
	}

	draftsDir, err := w.Resolve(hnJianyingDraftsRelDir)
	if err != nil {
		return HNHandoffSummary{}, foundation.ErrPlacementIntegrity
	}
	if err = os.MkdirAll(draftsDir, 0700); err != nil {
		return HNHandoffSummary{}, err
	}
	dinfo, err := os.Lstat(draftsDir)
	if err != nil || !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return HNHandoffSummary{}, foundation.ErrPlacementIntegrity
	}

	handoffID := uuid.NewString()
	stagingDir := filepath.Join(draftsDir, hnHandoffStagingPrefix+handoffID)
	finalDir := filepath.Join(draftsDir, handoffID)
	if err = os.Mkdir(stagingDir, 0700); err != nil {
		return HNHandoffSummary{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	stagingMediaDir := filepath.Join(stagingDir, "media")
	if err = os.Mkdir(stagingMediaDir, 0700); err != nil {
		return HNHandoffSummary{}, err
	}

	var bgmTrack *hnResolvedAudioTrack
	var voTrack *hnResolvedAudioTrack
	if bgmAudioID != "" || voAudioID != "" {
		stagingAudioDir := filepath.Join(stagingDir, "audio")
		if err = os.Mkdir(stagingAudioDir, 0700); err != nil {
			return HNHandoffSummary{}, err
		}
		if bgmAudioID != "" {
			asset, fileName, copyErr := copyVerifiedHNAudioForHandoff(w, projectID, bgmAudioID, stagingAudioDir, "bgm")
			if copyErr != nil {
				return HNHandoffSummary{}, copyErr
			}
			bgmTrack = &hnResolvedAudioTrack{
				Asset:    asset,
				FileName: fileName,
				Volume:   bgmVol,
				Loop:     bgmLoop,
				FadeOut:  bgmFadeOut,
			}
		}
		if voAudioID != "" {
			asset, fileName, copyErr := copyVerifiedHNAudioForHandoff(w, projectID, voAudioID, stagingAudioDir, "vo")
			if copyErr != nil {
				return HNHandoffSummary{}, copyErr
			}
			voTrack = &hnResolvedAudioTrack{
				Asset:    asset,
				FileName: fileName,
				Volume:   voVol,
				Offset:   voOffset,
			}
		}
	}

	videos := make([]hnJianyingVideoMaterial, 0, len(clips))
	segments := make([]hnJianyingSegment, 0, len(clips))
	clipFileNames := make([]string, 0, len(clips))
	fcpxmlClips := make([]hnFCPXMLClipSpec, 0, len(clips))

	_, ffprobeAvailable := hnResolveFFprobeExecutable()
	for idx, clip := range clips {
		lc := &layoutClips[idx]
		dstClipPath := filepath.Join(stagingMediaDir, lc.ClipFileName)
		if err = copyVerifiedHNClip(w, clip.result.ArchivedRelativePath, clip.result.ByteLength, clip.result.SHA256, dstClipPath); err != nil {
			return HNHandoffSummary{}, err
		}
		if ffprobeAvailable {
			probeInfo := probeHNMediaWithFFprobe(ctx, dstClipPath)
			if probeInfo.HasVideo {
				lc.HasAudio = probeInfo.HasAudio
			}
		}
		clipFileNames = append(clipFileNames, lc.ClipFileName)

		sourceMicros := int64(math.Round(lc.SourceDuration * 1_000_000))
		trimInMicros := int64(math.Round(lc.TrimIn * 1_000_000))
		effMicros := int64(math.Round(lc.EffectiveDur * 1_000_000))
		startMicros := int64(math.Round(lc.TimelineStart * 1_000_000))
		if effMicros <= 0 {
			effMicros = hnHandoffFallbackClipMicros
		}

		materialID := uuid.NewString()
		segmentID := uuid.NewString()
		finalClipAbsPath := filepath.Join(finalDir, "media", lc.ClipFileName)
		videos = append(videos, hnJianyingVideoMaterial{
			ID:           materialID,
			Path:         filepath.ToSlash(finalClipAbsPath),
			Duration:     sourceMicros,
			Type:         "video",
			MaterialName: lc.ClipFileName,
		})
		segments = append(segments, hnJianyingSegment{
			ID:              segmentID,
			MaterialID:      materialID,
			TargetTimerange: hnJianyingTimeRange{Start: startMicros, Duration: effMicros},
			SourceTimerange: hnJianyingTimeRange{Start: trimInMicros, Duration: effMicros},
			Speed:           1.0,
		})
		fcpxmlClips = append(fcpxmlClips, hnFCPXMLClipSpec{
			Name:              lc.ShotLabel,
			FileName:          lc.ClipFileName,
			FinalAbsPath:      finalClipAbsPath,
			SourceDurationSec: lc.SourceDuration,
			TrimInSec:         lc.TrimIn,
			EffectiveDurSec:   lc.EffectiveDur,
			TimelineStartSec:  lc.TimelineStart,
			HasAudio:          lc.HasAudio,
		})
	}

	fcpxmlAudioTracks := make([]hnFCPXMLAudioTrackSpec, 0, 2)
	if bgmTrack != nil {
		srcDur := totalDurationSec
		if bgmTrack.Asset.DurationSeconds != nil && *bgmTrack.Asset.DurationSeconds > 0 {
			srcDur = *bgmTrack.Asset.DurationSeconds
		}
		clipDur := totalDurationSec
		if !bgmTrack.Loop && srcDur < clipDur {
			clipDur = srcDur
		}
		fcpxmlAudioTracks = append(fcpxmlAudioTracks, hnFCPXMLAudioTrackSpec{
			Name:            bgmTrack.Asset.Label,
			FileName:        bgmTrack.FileName,
			FinalAbsPath:    filepath.Join(finalDir, "audio", bgmTrack.FileName),
			DurationSec:     srcDur,
			TimelineStart:   0,
			ClipDurationSec: clipDur,
			Volume:          bgmTrack.Volume,
			Lane:            -1,
			Role:            "music",
		})
	}
	if voTrack != nil {
		srcDur := totalDurationSec
		if voTrack.Asset.DurationSeconds != nil && *voTrack.Asset.DurationSeconds > 0 {
			srcDur = *voTrack.Asset.DurationSeconds
		}
		remaining := math.Max(0.1, totalDurationSec-voTrack.Offset)
		clipDur := math.Min(srcDur, remaining)
		fcpxmlAudioTracks = append(fcpxmlAudioTracks, hnFCPXMLAudioTrackSpec{
			Name:            voTrack.Asset.Label,
			FileName:        voTrack.FileName,
			FinalAbsPath:    filepath.Join(finalDir, "audio", voTrack.FileName),
			DurationSec:     srcDur,
			TimelineStart:   voTrack.Offset,
			ClipDurationSec: clipDur,
			Volume:          voTrack.Volume,
			Lane:            -2,
			Role:            "dialogue",
		})
	}

	totalMicros := int64(math.Round(totalDurationSec * 1_000_000))
	draftContent := hnJianyingDraftContent{
		CanvasConfig: hnJianyingCanvasConfig{
			Width:  width,
			Height: height,
			Ratio:  aspectRatio,
		},
		Duration: totalMicros,
		FPS:      fps,
		Materials: hnJianyingMaterials{
			Videos: videos,
			Audios: []any{},
			Texts:  []any{},
		},
		Tracks: []hnJianyingTrack{
			{
				ID:       uuid.NewString(),
				Type:     "video",
				Segments: segments,
			},
		},
	}
	if err = writeHNJSONFile(filepath.Join(stagingDir, hnHandoffDraftContentFile), draftContent); err != nil {
		return HNHandoffSummary{}, err
	}

	now := time.Now().UTC()
	unixSec := now.Unix()
	draftMeta := hnJianyingDraftMetaInfo{
		DraftID:             handoffID,
		DraftName:           draftName,
		DraftCover:          "",
		TmDraftCreate:       unixSec,
		TmDraftModified:     unixSec,
		CloudDraftCoverPath: "",
	}
	if err = writeHNJSONFile(filepath.Join(stagingDir, hnHandoffDraftMetaFile), draftMeta); err != nil {
		return HNHandoffSummary{}, err
	}

	effectiveTransType := "none"
	effectiveTransDur := 0.0
	if transType != "none" && len(layoutClips) > 1 {
		effectiveTransType = transType
		effectiveTransDur = transDur
	}

	fcpxmlBytes := buildHNFCPXML19(hnFCPXMLBuildInput{
		ProjectName:    draftName,
		Width:          width,
		Height:         height,
		FPS:            fps,
		TotalDuration:  totalDurationSec,
		Clips:          fcpxmlClips,
		TransitionType: effectiveTransType,
		TransitionDur:  effectiveTransDur,
		AudioTracks:    fcpxmlAudioTracks,
	})
	if err = os.WriteFile(filepath.Join(stagingDir, hnHandoffFCPXMLFile), fcpxmlBytes, 0600); err != nil {
		return HNHandoffSummary{}, err
	}

	subtitlesRelPath := ""
	if srtBytes := buildHNSRTSubtitles(subtitleCues); len(srtBytes) > 0 {
		if err = os.WriteFile(filepath.Join(stagingDir, hnHandoffSubtitlesFile), srtBytes, 0600); err != nil {
			return HNHandoffSummary{}, err
		}
		subtitlesRelPath = hnJianyingDraftsRelDir + "/" + handoffID + "/" + hnHandoffSubtitlesFile
	}

	needsFilter := anyTrimApplied ||
		effectiveTransType != "none" ||
		(input.BurnSubtitles && len(subtitleCues) > 0) ||
		bgmTrack != nil ||
		voTrack != nil ||
		math.Abs(origVol-1.0) > 0.001

	draftRelDir := hnJianyingDraftsRelDir + "/" + handoffID
	summary := HNHandoffSummary{
		HandoffID:                 handoffID,
		ProjectID:                 projectID,
		DraftName:                 draftName,
		AspectRatio:               aspectRatio,
		FPS:                       fps,
		ItemCount:                 len(clips),
		TotalDurationSeconds:      totalDurationSec,
		DurationEstimated:         durationEstimated,
		DraftRelativePath:         draftRelDir,
		DraftContentRelativePath:  draftRelDir + "/" + hnHandoffDraftContentFile,
		DraftMetaRelativePath:     draftRelDir + "/" + hnHandoffDraftMetaFile,
		FCPXMLRelativePath:        draftRelDir + "/" + hnHandoffFCPXMLFile,
		SubtitlesRelativePath:     subtitlesRelPath,
		FineCutApplied:            needsFilter,
		TransitionType:            effectiveTransType,
		TransitionDurationSeconds: effectiveTransDur,
		SubtitleCount:             len(subtitleCues),
		BurnSubtitles:             input.BurnSubtitles && len(subtitleCues) > 0,
		HasBGM:                    bgmTrack != nil,
		HasVoiceover:              voTrack != nil,
		CreatedAt:                 now.Format(time.RFC3339Nano),
	}

	if input.IncludeRoughCut {
		ffmpegBin, ok := hnResolveFFmpegExecutable()
		if !ok {
			summary.RoughCutGenerated = false
			summary.RoughCutNote = "FFMPEG_UNAVAILABLE"
		} else if needsFilter {
			plan := hnFineCutPlan{
				Width:          width,
				Height:         height,
				FPS:            fps,
				Clips:          layoutClips,
				TransitionType: effectiveTransType,
				TransitionDur:  effectiveTransDur,
				BurnSubtitles:  input.BurnSubtitles && len(subtitleCues) > 0,
				SubtitleCues:   subtitleCues,
				OriginalVolume: origVol,
				BGM:            bgmTrack,
				Voiceover:      voTrack,
				TotalDuration:  totalDurationSec,
				NeedsFilter:    true,
			}
			if size, sum, note, generated := generateHNFineCut(ctx, ffmpegBin, stagingDir, plan); generated {
				summary.RoughCutGenerated = true
				summary.RoughCutRelativePath = draftRelDir + "/" + hnHandoffRoughCutFile
				summary.RoughCutByteLength = size
				summary.RoughCutSHA256 = sum
			} else {
				summary.RoughCutGenerated = false
				summary.RoughCutNote = note
			}
		} else if size, sum, note, generated := generateHNRoughCut(ctx, ffmpegBin, stagingDir, clipFileNames); generated {
			summary.RoughCutGenerated = true
			summary.RoughCutRelativePath = draftRelDir + "/" + hnHandoffRoughCutFile
			summary.RoughCutByteLength = size
			summary.RoughCutSHA256 = sum
		} else {
			summary.RoughCutGenerated = false
			summary.RoughCutNote = note
		}
	}

	if err = writeHNJSONFile(filepath.Join(stagingDir, hnHandoffManifestFile), summary); err != nil {
		return HNHandoffSummary{}, err
	}
	if err = os.Rename(stagingDir, finalDir); err != nil {
		return HNHandoffSummary{}, err
	}
	published = true
	return summary, nil
}

func openVerifiedHNHandoffFile(root, projectID, handoffID, fileName, mimeType string, maxBytes int64) (*os.File, int64, string, error) {
	if !validHNReferenceName(projectID) || !validHNReferenceName(handoffID) {
		return nil, 0, "", ErrHNHandoffInput
	}
	if strings.TrimSpace(root) == "" {
		return nil, 0, "", ErrHNHandoffNotFound
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return nil, 0, "", ErrHNHandoffNotFound
		}
		if errors.Is(err, foundation.ErrPlacementInput) {
			return nil, 0, "", ErrHNHandoffInput
		}
		return nil, 0, "", err
	}
	defer w.Close()

	relPath := hnJianyingDraftsRelDir + "/" + handoffID + "/" + fileName
	path, err := w.Resolve(relPath)
	if err != nil {
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	linfo, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, "", ErrHNHandoffNotFound
		}
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	if !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > maxBytes {
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, "", ErrHNHandoffNotFound
		}
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() <= 0 || finfo.Size() > maxBytes || !os.SameFile(linfo, finfo) {
		f.Close()
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	return f, finfo.Size(), mimeType, nil
}

// OpenHNRoughCutMedia opens a verified rough-cut-preview.mp4 strictly read-only.
func OpenHNRoughCutMedia(root, projectID, handoffID string) (*os.File, int64, string, error) {
	return openVerifiedHNHandoffFile(root, projectID, handoffID, hnHandoffRoughCutFile, "video/mp4", hnHandoffMaxRoughCutBytes)
}

// OpenHNFCPXMLFile opens a verified timeline.fcpxml strictly read-only.
func OpenHNFCPXMLFile(root, projectID, handoffID string) (*os.File, int64, string, error) {
	return openVerifiedHNHandoffFile(root, projectID, handoffID, hnHandoffFCPXMLFile, "application/xml; charset=utf-8", hnHandoffMaxFCPXMLBytes)
}

// OpenHNSubtitlesFile opens a verified subtitles.srt strictly read-only.
func OpenHNSubtitlesFile(root, projectID, handoffID string) (*os.File, int64, string, error) {
	return openVerifiedHNHandoffFile(root, projectID, handoffID, hnHandoffSubtitlesFile, "application/x-subrip; charset=utf-8", hnHandoffMaxSubtitlesBytes)
}
