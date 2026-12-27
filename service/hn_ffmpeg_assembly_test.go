package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestComputeHNTimelineLayoutValidationAndOverlap(t *testing.T) {
	clips := []hnResolvedFineCutClip{
		{SequenceItemID: "s1", EffectiveDur: 4.0, SubtitleText: "第一镜"},
		{SequenceItemID: "s2", EffectiveDur: 5.0, SubtitleText: "第二镜"},
	}

	layout, cues, total, err := computeHNTimelineLayout(clips, "dissolve", 0.5)
	if err != nil {
		t.Fatalf("computeHNTimelineLayout: %v", err)
	}
	if total != 8.5 || layout[0].TimelineStart != 0 || layout[0].TimelineEnd != 4.0 || layout[1].TimelineStart != 3.5 || layout[1].TimelineEnd != 8.5 {
		t.Fatalf("unexpected layout: total=%v layout=%+v", total, layout)
	}
	// Non-overlapping subtitle cues split across the transition midpoint.
	if len(cues) != 2 || cues[0].EndSec > cues[1].StartSec {
		t.Fatalf("cues overlapped or missing: %+v", cues)
	}

	// Transition longer than 40% of shorter clip (0.4 * 4.0 = 1.6s, try 1.5s on 2.0s clip -> 0.8s max) must fail.
	shortClips := []hnResolvedFineCutClip{
		{SequenceItemID: "s1", EffectiveDur: 2.0},
		{SequenceItemID: "s2", EffectiveDur: 5.0},
	}
	if _, _, _, err := computeHNTimelineLayout(shortClips, "fade", 1.0); !errors.Is(err, ErrHNHandoffInput) {
		t.Fatalf("expected ErrHNHandoffInput for overly long transition, got %v", err)
	}
}

func TestBuildHNFineCutFFmpegArgsFiltergraph(t *testing.T) {
	plan := hnFineCutPlan{
		Width:  1920,
		Height: 1080,
		FPS:    24,
		Clips: []hnResolvedFineCutClip{
			{
				ClipFileName:  "001_r1.mp4",
				TrimIn:        0.5,
				EffectiveDur:  3.5,
				TimelineStart: 0,
				TimelineEnd:   3.5,
				HasAudio:      true,
			},
			{
				ClipFileName:  "002_r2.mp4",
				TrimIn:        0,
				EffectiveDur:  4.0,
				TimelineStart: 3.0,
				TimelineEnd:   7.0,
				HasAudio:      false,
			},
		},
		TransitionType: "dissolve",
		TransitionDur:  0.5,
		BurnSubtitles:  true,
		SubtitleCues:   []hnSubtitleCue{{StartSec: 0, EndSec: 3.25, Text: "Hello"}},
		OriginalVolume: 0.8,
		BGM:            &hnResolvedAudioTrack{FileName: "bgm_a1.wav", Volume: 0.3, Loop: true, FadeOut: 1.0},
		Voiceover:      &hnResolvedAudioTrack{FileName: "vo_a2.wav", Volume: 1.1, Offset: 1.25},
		TotalDuration:  7.0,
		NeedsFilter:    true,
	}

	args, err := buildHNFineCutFFmpegArgs(plan, hnHandoffRoughCutFile)
	if err != nil {
		t.Fatalf("buildHNFineCutFFmpegArgs: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-ss 0.500 -t 3.500 -i media/001_r1.mp4",
		"-t 4.000 -i media/002_r2.mp4",
		"-stream_loop -1 -i audio/bgm_a1.wav",
		"-i audio/vo_a2.wav",
		"asetpts=PTS-STARTPTS,apad=whole_dur=3.500,atrim=0:3.500,asetpts=PTS-STARTPTS[a0]",
		"anullsrc=r=48000:cl=stereo,atrim=0:4.000",
		"xfade=transition=dissolve:duration=0.500:offset=3.000",
		"acrossfade=d=0.500:c1=tri:c2=tri",
		"subtitles=subtitles.srt:",
		"afade=t=out:st=6.000:d=1.000",
		"adelay=1250|1250",
		"amix=inputs=3:duration=first:dropout_transition=0:normalize=0,alimiter=limit=0.95[aout]",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected filter fragment %q in:\n%s", want, joined)
		}
	}
}

func TestCreateHNJianyingDraftFineCutWithRealFFmpegAndFCPXML(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		if _, statErr := os.Stat(`C:\ffmpeg6.0\bin\ffmpeg.exe`); statErr == nil {
			ffmpegBin = `C:\ffmpeg6.0\bin\ffmpeg.exe`
		} else {
			t.Skip("ffmpeg not available on host")
		}
	}
	prevFFmpeg := hnResolveFFmpegExecutable
	hnResolveFFmpegExecutable = func() (string, bool) { return ffmpegBin, true }
	t.Cleanup(func() { hnResolveFFmpegExecutable = prevFFmpeg })

	root := t.TempDir()
	projectID := "proj-fine-cut-e2e"
	workTmp := t.TempDir()

	// Clip 1: 2.0s video + sine audio; Clip 2: 2.0s silent video (exercises anullsrc fallback!).
	c1Path := filepath.Join(workTmp, "c1.mp4")
	c2Path := filepath.Join(workTmp, "c2.mp4")
	if out, err := exec.Command(
		ffmpegBin, "-y",
		"-f", "lavfi", "-i", "color=c=navy:s=320x180:r=24:d=2.0",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=2.0",
		"-pix_fmt", "yuv420p", "-c:v", "libx264", "-c:a", "aac", "-movflags", "+faststart", c1Path,
	).CombinedOutput(); err != nil {
		t.Fatalf("generate clip1: %v\n%s", err, string(out))
	}
	if out, err := exec.Command(
		ffmpegBin, "-y",
		"-f", "lavfi", "-i", "color=c=maroon:s=320x180:r=24:d=2.0",
		"-pix_fmt", "yuv420p", "-c:v", "libx264", "-an", "-movflags", "+faststart", c2Path,
	).CombinedOutput(); err != nil {
		t.Fatalf("generate clip2: %v\n%s", err, string(out))
	}
	clip1, _ := os.ReadFile(c1Path)
	clip2, _ := os.ReadFile(c2Path)

	addShot := func(nodeID, label string, data []byte) string {
		shot, err := EnsureShotForSourceNode(root, projectID, nodeID, label)
		if err != nil {
			t.Fatalf("EnsureShot: %v", err)
		}
		gen, err := PrepareLocalGeneration(root, projectID, HNGenerationPrepareInput{
			NodeID:         nodeID,
			ShotID:         shot.ShotID,
			PromptSnapshot: "Fine cut test " + label,
			Model:          "gemini-omni-1.2-flash",
			Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"2","vquality":"720p"}`),
			SourceBaseline: HNGenerationSourceBaseline,
		})
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		sum := sha256.Sum256(data)
		arch, err := ArchiveLocalResult(root, projectID, gen.GenerationID, "", "video/mp4", bytes.NewReader(data), int64(len(data)), hex.EncodeToString(sum[:]))
		if err != nil {
			t.Fatalf("Archive: %v", err)
		}
		cand, err := EnsureCandidateForArchivedResult(root, projectID, shot.ShotID, arch.ResultID, "C1")
		if err != nil {
			t.Fatalf("Candidate: %v", err)
		}
		if _, err := SelectLocalCandidate(root, projectID, shot.ShotID, cand.CandidateID); err != nil {
			t.Fatalf("Select: %v", err)
		}
		seqItem, err := AddLocalSequenceItem(root, projectID, "main", cand.CandidateID)
		if err != nil {
			t.Fatalf("AddSeq: %v", err)
		}
		return seqItem.SequenceItemID
	}

	seq1 := addShot("node-1", "开场海浪", clip1)
	seq2 := addShot("node-2", "落日余晖", clip2)

	// Upload a 1.5s synthetic WAV BGM.
	wav := makeSyntheticWAVBytes(1.5, 48000)
	bgm, err := UploadHNAudioAsset(context.Background(), root, projectID, "测试配乐", "bgm.wav", bytes.NewReader(wav), int64(len(wav)))
	if err != nil {
		t.Fatalf("UploadHNAudioAsset: %v", err)
	}

	trimIn := 0.2
	trimOut := 1.7
	origVol := 0.7
	bgmVol := 0.4
	bgmLoop := true
	fadeOut := 0.5

	summary, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{
		DraftName:       "精剪实测短片",
		AspectRatio:     "16:9",
		FPS:             24,
		IncludeRoughCut: true,
		Clips: []HNHandoffClipEdit{
			{SequenceItemID: seq1, TrimInSeconds: &trimIn, TrimOutSeconds: &trimOut, SubtitleText: "第一镜字幕"},
			{SequenceItemID: seq2, SubtitleText: "第二镜字幕"},
		},
		Transition:    &HNHandoffTransition{Type: "dissolve", DurationSeconds: 0.4},
		BurnSubtitles: true,
		AudioMix: &HNHandoffAudioMix{
			OriginalVolume:    &origVol,
			BgmAudioID:        bgm.AudioID,
			BgmVolume:         &bgmVol,
			BgmLoop:           &bgmLoop,
			BgmFadeOutSeconds: &fadeOut,
		},
	})
	if err != nil {
		t.Fatalf("CreateHNJianyingDraft fine-cut: %v", err)
	}

	// Expected total duration: 1.5 + 2.0 - 0.4 = 3.1s.
	if !summary.FineCutApplied || !summary.RoughCutGenerated || summary.RoughCutByteLength <= 0 {
		t.Fatalf("expected fine-cut MP4 generated, got %+v", summary)
	}
	if summary.FPS != 24 || summary.TransitionType != "dissolve" || summary.SubtitleCount != 2 || !summary.BurnSubtitles || !summary.HasBGM {
		t.Fatalf("unexpected fine-cut summary metadata: %+v", summary)
	}
	if summary.FCPXMLRelativePath == "" || summary.SubtitlesRelativePath == "" {
		t.Fatalf("missing FCPXML or SRT relative path: %+v", summary)
	}
	if summary.TotalDurationSeconds < 3.05 || summary.TotalDurationSeconds > 3.15 {
		t.Fatalf("expected total duration ~3.1s, got %v", summary.TotalDurationSeconds)
	}

	// Verify FCPXML & SRT endpoints return verified file contents.
	fXML, _, xmlMime, err := OpenHNFCPXMLFile(root, projectID, summary.HandoffID)
	if err != nil {
		t.Fatalf("OpenHNFCPXMLFile: %v", err)
	}
	xmlBytes, _ := io.ReadAll(fXML)
	fXML.Close()
	if !strings.Contains(xmlMime, "application/xml") || !strings.Contains(string(xmlBytes), `<fcpxml version="1.9">`) || !strings.Contains(string(xmlBytes), `lane="-1"`) {
		t.Fatalf("unexpected FCPXML output: mime=%s len=%d", xmlMime, len(xmlBytes))
	}

	fSRT, _, srtMime, err := OpenHNSubtitlesFile(root, projectID, summary.HandoffID)
	if err != nil {
		t.Fatalf("OpenHNSubtitlesFile: %v", err)
	}
	srtBytes, _ := io.ReadAll(fSRT)
	fSRT.Close()
	if !strings.Contains(srtMime, "subrip") || !strings.Contains(string(srtBytes), "第一镜字幕") || !strings.Contains(string(srtBytes), "第二镜字幕") {
		t.Fatalf("unexpected SRT output: mime=%s content=%s", srtMime, string(srtBytes))
	}

	// Verify voiceover offset beyond sequence end is rejected.
	badOffset := 5.0
	if _, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{
		DraftName:       "越界旁白",
		AspectRatio:     "16:9",
		FPS:             24,
		IncludeRoughCut: false,
		AudioMix: &HNHandoffAudioMix{
			VoiceoverAudioID:       bgm.AudioID,
			VoiceoverOffsetSeconds: &badOffset,
		},
	}); !errors.Is(err, ErrHNHandoffInput) {
		t.Fatalf("expected ErrHNHandoffInput for out-of-range voiceover offset, got %v", err)
	}

	// Verify JSON summary never leaks host root path.
	rawSummary, _ := json.Marshal(summary)
	if strings.Contains(string(rawSummary), filepath.ToSlash(root)) || strings.Contains(string(rawSummary), root) {
		t.Fatalf("summary JSON leaked host root: %s", string(rawSummary))
	}
}
