package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var hnHandoffSafeAudioFile = regexp.MustCompile(`^(bgm|vo)_[A-Za-z0-9][A-Za-z0-9_-]{0,127}\.(wav|mp3|m4a|aac)$`)

const (
	hnHandoffDefaultFPS        = 30
	hnHandoffMinClipDurSec     = 0.2
	hnHandoffMinTransDurSec    = 0.2
	hnHandoffMaxTransDurSec    = 1.5
	hnHandoffDefaultTransDur   = 0.5
	hnHandoffMaxSubtitleRunes  = 200
	hnHandoffFineCutTimeout    = 180 * time.Second
	hnHandoffMaxVolume         = 1.5
	hnHandoffDefaultBGMVolume  = 0.35
	hnHandoffDefaultBGMFadeOut = 1.0
)

// HNHandoffClipEdit overrides per-clip trim range and subtitle text for a sequence item.
type HNHandoffClipEdit struct {
	SequenceItemID string   `json:"sequenceItemId"`
	TrimInSeconds  *float64 `json:"trimInSeconds,omitempty"`
	TrimOutSeconds *float64 `json:"trimOutSeconds,omitempty"`
	SubtitleText   string   `json:"subtitleText,omitempty"`
}

// HNHandoffTransition configures uniform inter-clip transitions.
type HNHandoffTransition struct {
	Type            string  `json:"type"`
	DurationSeconds float64 `json:"durationSeconds,omitempty"`
}

// HNHandoffAudioMix configures original audio level, background music, and voiceover mixing.
type HNHandoffAudioMix struct {
	OriginalVolume         *float64 `json:"originalVolume,omitempty"`
	BgmAudioID             string   `json:"bgmAudioId,omitempty"`
	BgmVolume              *float64 `json:"bgmVolume,omitempty"`
	BgmLoop                *bool    `json:"bgmLoop,omitempty"`
	BgmFadeOutSeconds      *float64 `json:"bgmFadeOutSeconds,omitempty"`
	VoiceoverAudioID       string   `json:"voiceoverAudioId,omitempty"`
	VoiceoverVolume        *float64 `json:"voiceoverVolume,omitempty"`
	VoiceoverOffsetSeconds *float64 `json:"voiceoverOffsetSeconds,omitempty"`
}

type hnResolvedFineCutClip struct {
	SequenceItemID   string
	ResultID         string
	ShotID           string
	ShotLabel        string
	ClipFileName     string
	SourceDuration   float64
	TrimIn           float64
	TrimOut          float64
	EffectiveDur     float64
	TimelineStart    float64
	TimelineEnd      float64
	HasAudio         bool
	SubtitleText     string
	TrimApplied      bool
}

type hnResolvedAudioTrack struct {
	Asset    HNAudioAssetSummary
	FileName string
	Volume   float64
	Loop     bool
	FadeOut  float64
	Offset   float64
}

type hnFineCutPlan struct {
	Width          int
	Height         int
	FPS            int
	Clips          []hnResolvedFineCutClip
	TransitionType string
	TransitionDur  float64
	BurnSubtitles  bool
	SubtitleCues   []hnSubtitleCue
	OriginalVolume float64
	BGM            *hnResolvedAudioTrack
	Voiceover      *hnResolvedAudioTrack
	TotalDuration  float64
	NeedsFilter    bool
}

func normalizeHNFPS(raw int) (int, error) {
	if raw == 0 {
		return hnHandoffDefaultFPS, nil
	}
	if raw == 24 || raw == 30 {
		return raw, nil
	}
	return 0, ErrHNHandoffInput
}

func normalizeHNTransition(tr *HNHandoffTransition) (string, float64, error) {
	if tr == nil {
		return "none", 0, nil
	}
	t := strings.TrimSpace(strings.ToLower(tr.Type))
	if t == "" || t == "none" {
		return "none", 0, nil
	}
	switch t {
	case "fade", "dissolve", "wipeleft", "wiperight", "slideleft":
	default:
		return "", 0, ErrHNHandoffInput
	}
	dur := tr.DurationSeconds
	if dur == 0 {
		dur = hnHandoffDefaultTransDur
	}
	if math.IsNaN(dur) || math.IsInf(dur, 0) || dur < hnHandoffMinTransDurSec || dur > hnHandoffMaxTransDurSec {
		return "", 0, ErrHNHandoffInput
	}
	return t, math.Round(dur*1000) / 1000, nil
}

func normalizeHNSubtitleText(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if utf8.RuneCountInString(trimmed) > hnHandoffMaxSubtitleRunes {
		return "", ErrHNHandoffInput
	}
	rawLines := strings.Split(strings.ReplaceAll(trimmed, "\r", ""), "\n")
	nonEmpty := make([]string, 0, 3)
	for _, ln := range rawLines {
		for _, r := range ln {
			if r < 0x20 || r == 0x7f {
				return "", ErrHNHandoffInput
			}
		}
		cleanLine := strings.TrimSpace(ln)
		if cleanLine == "" {
			continue
		}
		nonEmpty = append(nonEmpty, cleanLine)
		if len(nonEmpty) > 3 {
			return "", ErrHNHandoffInput
		}
	}
	return strings.Join(nonEmpty, "\n"), nil
}

func validateHNVolume(ptr *float64, fallback float64) (float64, error) {
	if ptr == nil {
		return fallback, nil
	}
	v := *ptr
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > hnHandoffMaxVolume {
		return 0, ErrHNHandoffInput
	}
	return math.Round(v*1000) / 1000, nil
}

func computeHNTimelineLayout(clips []hnResolvedFineCutClip, transType string, transDur float64) ([]hnResolvedFineCutClip, []hnSubtitleCue, float64, error) {
	effectiveTrans := 0.0
	if transType != "none" && len(clips) > 1 {
		effectiveTrans = transDur
		for i := 0; i < len(clips)-1; i++ {
			minAdj := math.Min(clips[i].EffectiveDur, clips[i+1].EffectiveDur)
			if effectiveTrans > minAdj*0.4+0.001 {
				return nil, nil, 0, ErrHNHandoffInput
			}
		}
	}

	out := make([]hnResolvedFineCutClip, len(clips))
	copy(out, clips)
	var cursor float64
	for i := range out {
		if i > 0 && effectiveTrans > 0 {
			cursor -= effectiveTrans
			if cursor < 0 {
				cursor = 0
			}
		}
		out[i].TimelineStart = math.Round(cursor*1000) / 1000
		cursor += out[i].EffectiveDur
		out[i].TimelineEnd = math.Round(cursor*1000) / 1000
	}

	cues := make([]hnSubtitleCue, 0, len(out))
	for i, c := range out {
		if c.SubtitleText == "" {
			continue
		}
		start := c.TimelineStart
		end := c.TimelineEnd
		if i > 0 && effectiveTrans > 0 {
			start += effectiveTrans / 2
		}
		if i < len(out)-1 && effectiveTrans > 0 {
			end -= effectiveTrans / 2
		}
		if end <= start+0.05 {
			start = c.TimelineStart
			end = c.TimelineEnd
		}
		cues = append(cues, hnSubtitleCue{
			StartSec: math.Round(start*1000) / 1000,
			EndSec:   math.Round(end*1000) / 1000,
			Text:     c.SubtitleText,
		})
	}

	totalDur := 0.0
	if len(out) > 0 {
		totalDur = out[len(out)-1].TimelineEnd
	}
	return out, cues, totalDur, nil
}

func buildHNFineCutFFmpegArgs(plan hnFineCutPlan, outputFileName string) ([]string, error) {
	if len(plan.Clips) == 0 {
		return nil, ErrHNHandoffEmptySequence
	}

	args := []string{"-y"}
	for _, c := range plan.Clips {
		if !hnHandoffSafeClipFile.MatchString(c.ClipFileName) {
			return nil, ErrHNHandoffInput
		}
		if c.TrimIn > 0 {
			args = append(args, "-ss", fmt.Sprintf("%.3f", c.TrimIn))
		}
		args = append(args, "-t", fmt.Sprintf("%.3f", c.EffectiveDur), "-i", "media/"+c.ClipFileName)
	}

	nextInputIdx := len(plan.Clips)
	bgmIdx := -1
	if plan.BGM != nil {
		if !hnHandoffSafeAudioFile.MatchString(plan.BGM.FileName) {
			return nil, ErrHNHandoffInput
		}
		if plan.BGM.Loop {
			args = append(args, "-stream_loop", "-1")
		}
		args = append(args, "-i", "audio/"+plan.BGM.FileName)
		bgmIdx = nextInputIdx
		nextInputIdx++
	}
	voIdx := -1
	if plan.Voiceover != nil {
		if !hnHandoffSafeAudioFile.MatchString(plan.Voiceover.FileName) {
			return nil, ErrHNHandoffInput
		}
		args = append(args, "-i", "audio/"+plan.Voiceover.FileName)
		voIdx = nextInputIdx
		nextInputIdx++
	}

	filters := make([]string, 0, len(plan.Clips)*4+8)
	for i, c := range plan.Clips {
		filters = append(
			filters,
			fmt.Sprintf(
				"[%d:v]scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,setsar=1,fps=%d,format=yuv420p,setpts=PTS-STARTPTS[v%d]",
				i, plan.Width, plan.Height, plan.Width, plan.Height, plan.FPS, i,
			),
		)
		if c.HasAudio {
			filters = append(
				filters,
				fmt.Sprintf(
					"[%d:a]aformat=sample_fmts=fltp:sample_rates=48000:channel_layouts=stereo,asetpts=PTS-STARTPTS,apad=whole_dur=%.3f,atrim=0:%.3f,asetpts=PTS-STARTPTS[a%d]",
					i, c.EffectiveDur, c.EffectiveDur, i,
				),
			)
		} else {
			filters = append(
				filters,
				fmt.Sprintf(
					"anullsrc=r=48000:cl=stereo,atrim=0:%.3f,asetpts=PTS-STARTPTS[a%d]",
					c.EffectiveDur, i,
				),
			)
		}
	}

	vJoined := "[v0]"
	aJoined := "[a0]"
	if len(plan.Clips) > 1 {
		if plan.TransitionType != "none" && plan.TransitionDur > 0 {
			prevV := "[v0]"
			prevA := "[a0]"
			for i := 1; i < len(plan.Clips); i++ {
				outV := fmt.Sprintf("[vx%d]", i)
				outA := fmt.Sprintf("[ax%d]", i)
				if i == len(plan.Clips)-1 {
					outV = "[vjoined]"
					outA = "[ajoined]"
				}
				offset := plan.Clips[i].TimelineStart
				filters = append(
					filters,
					fmt.Sprintf("%s[v%d]xfade=transition=%s:duration=%.3f:offset=%.3f%s", prevV, i, plan.TransitionType, plan.TransitionDur, offset, outV),
				)
				filters = append(
					filters,
					fmt.Sprintf("%s[a%d]acrossfade=d=%.3f:c1=tri:c2=tri%s", prevA, i, plan.TransitionDur, outA),
				)
				prevV = outV
				prevA = outA
			}
			vJoined = "[vjoined]"
			aJoined = "[ajoined]"
		} else {
			var concatIn strings.Builder
			for i := range plan.Clips {
				fmt.Fprintf(&concatIn, "[v%d][a%d]", i, i)
			}
			filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=1:a=1[vjoined][ajoined]", concatIn.String(), len(plan.Clips)))
			vJoined = "[vjoined]"
			aJoined = "[ajoined]"
		}
	}

	vOut := vJoined
	if plan.BurnSubtitles && len(plan.SubtitleCues) > 0 {
		filters = append(
			filters,
			fmt.Sprintf(
				"%ssubtitles=%s:force_style='FontSize=20,PrimaryColour=&H00FFFFFF,OutlineColour=&H00000000,Outline=2,MarginV=28'[vsub]",
				vJoined, hnHandoffSubtitlesFile,
			),
		)
		vOut = "[vsub]"
	}

	aOut := aJoined
	needAudioMix := bgmIdx >= 0 || voIdx >= 0 || math.Abs(plan.OriginalVolume-1.0) > 0.001
	if needAudioMix {
		filters = append(filters, fmt.Sprintf("%svolume=%.3f[amain]", aJoined, plan.OriginalVolume))
		mixLabels := []string{"[amain]"}

		if bgmIdx >= 0 && plan.BGM != nil {
			bgmChain := fmt.Sprintf(
				"[%d:a]aformat=sample_fmts=fltp:sample_rates=48000:channel_layouts=stereo,asetpts=PTS-STARTPTS,atrim=0:%.3f,asetpts=PTS-STARTPTS,volume=%.3f",
				bgmIdx, plan.TotalDuration, plan.BGM.Volume,
			)
			if plan.BGM.FadeOut > 0 && plan.TotalDuration > 0.2 {
				fadeDur := math.Min(plan.BGM.FadeOut, plan.TotalDuration*0.5)
				fadeStart := math.Max(0, plan.TotalDuration-fadeDur)
				bgmChain += fmt.Sprintf(",afade=t=out:st=%.3f:d=%.3f", fadeStart, fadeDur)
			}
			bgmChain += "[abgm]"
			filters = append(filters, bgmChain)
			mixLabels = append(mixLabels, "[abgm]")
		}

		if voIdx >= 0 && plan.Voiceover != nil {
			voChain := fmt.Sprintf("[%d:a]aformat=sample_fmts=fltp:sample_rates=48000:channel_layouts=stereo,asetpts=PTS-STARTPTS", voIdx)
			delayMs := int64(math.Round(plan.Voiceover.Offset * 1000))
			if delayMs > 0 {
				voChain += fmt.Sprintf(",adelay=%d|%d", delayMs, delayMs)
			}
			voChain += fmt.Sprintf(",atrim=0:%.3f,asetpts=PTS-STARTPTS,volume=%.3f[avo]", plan.TotalDuration, plan.Voiceover.Volume)
			filters = append(filters, voChain)
			mixLabels = append(mixLabels, "[avo]")
		}

		if len(mixLabels) == 1 {
			aOut = "[amain]"
		} else {
			filters = append(
				filters,
				fmt.Sprintf("%samix=inputs=%d:duration=first:dropout_transition=0:normalize=0,alimiter=limit=0.95[aout]", strings.Join(mixLabels, ""), len(mixLabels)),
			)
			aOut = "[aout]"
		}
	}

	args = append(
		args,
		"-filter_complex", strings.Join(filters, ";"),
		"-map", vOut,
		"-map", aOut,
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "20",
		"-pix_fmt", "yuv420p",
		"-c:a", "aac",
		"-b:a", "192k",
		"-ar", "48000",
		"-ac", "2",
		"-movflags", "+faststart",
		outputFileName,
	)
	return args, nil
}

func linkOrCopyFile(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}

func stageShortFineCutWorkDir(stagingDir string, plan hnFineCutPlan) (string, func(), error) {
	tmpDir, err := os.MkdirTemp("", "hn-fc-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	mediaDir := filepath.Join(tmpDir, "media")
	if err := os.Mkdir(mediaDir, 0700); err != nil {
		cleanup()
		return "", nil, err
	}
	for _, c := range plan.Clips {
		if err := linkOrCopyFile(filepath.Join(stagingDir, "media", c.ClipFileName), filepath.Join(mediaDir, c.ClipFileName)); err != nil {
			cleanup()
			return "", nil, err
		}
	}

	if plan.BGM != nil || plan.Voiceover != nil {
		audioDir := filepath.Join(tmpDir, "audio")
		if err := os.Mkdir(audioDir, 0700); err != nil {
			cleanup()
			return "", nil, err
		}
		if plan.BGM != nil {
			if err := linkOrCopyFile(filepath.Join(stagingDir, "audio", plan.BGM.FileName), filepath.Join(audioDir, plan.BGM.FileName)); err != nil {
				cleanup()
				return "", nil, err
			}
		}
		if plan.Voiceover != nil {
			if err := linkOrCopyFile(filepath.Join(stagingDir, "audio", plan.Voiceover.FileName), filepath.Join(audioDir, plan.Voiceover.FileName)); err != nil {
				cleanup()
				return "", nil, err
			}
		}
	}

	if plan.BurnSubtitles && len(plan.SubtitleCues) > 0 {
		srcSub := filepath.Join(stagingDir, hnHandoffSubtitlesFile)
		dstSub := filepath.Join(tmpDir, hnHandoffSubtitlesFile)
		if err := linkOrCopyFile(srcSub, dstSub); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return tmpDir, cleanup, nil
}

func generateHNFineCut(ctx context.Context, ffmpegBin, stagingDir string, plan hnFineCutPlan) (size int64, sha256Hex string, note string, ok bool) {
	args, err := buildHNFineCutFFmpegArgs(plan, hnHandoffRoughCutFile)
	if err != nil {
		return 0, "", "FFMPEG_FINE_CUT_FAILED", false
	}

	outPath := filepath.Join(stagingDir, hnHandoffRoughCutFile)
	// Always use a clean short temp working directory when burning subtitles or when stagingDir is long,
	// avoiding Windows MAX_PATH and libass drive-colon/special-char escaping pitfalls.
	useShortWorkDir := (plan.BurnSubtitles && len(plan.SubtitleCues) > 0) || len(stagingDir) > hnHandoffMaxCmdDirLen
	workDir := stagingDir
	if useShortWorkDir {
		shortDir, cleanup, err := stageShortFineCutWorkDir(stagingDir, plan)
		if err != nil {
			return 0, "", "FFMPEG_FINE_CUT_FAILED", false
		}
		defer cleanup()
		workDir = shortDir
	}

	runCtx, cancel := context.WithTimeout(ctx, hnHandoffFineCutTimeout)
	defer cancel()

	workOutPath := filepath.Join(workDir, hnHandoffRoughCutFile)
	if err := runHNFFmpegConcat(runCtx, ffmpegBin, workDir, args); err == nil {
		if useShortWorkDir {
			if _, _, valid := inspectHNRoughCutFile(workOutPath); valid {
				if err := copyFileBounded(workOutPath, outPath, hnHandoffMaxRoughCutBytes); err == nil {
					if s, sum, finalOK := inspectHNRoughCutFile(outPath); finalOK {
						return s, sum, "", true
					}
				}
			}
		} else {
			if s, sum, valid := inspectHNRoughCutFile(outPath); valid {
				return s, sum, "", true
			}
		}
	}
	_ = os.Remove(workOutPath)
	_ = os.Remove(outPath)
	return 0, "", "FFMPEG_FINE_CUT_FAILED", false
}
