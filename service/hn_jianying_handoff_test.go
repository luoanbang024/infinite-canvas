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

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

func addSyntheticClipToMainSequence(t *testing.T, root, projectID, nodeID string, payload []byte, durationSec *float64) (resultID string) {
	t.Helper()
	s, err := EnsureShotForSourceNode(root, projectID, nodeID, "Shot-"+nodeID)
	if err != nil {
		t.Fatalf("EnsureShotForSourceNode: %v", err)
	}
	in := hnTestInput()
	in.NodeID = nodeID
	in.ShotID = s.ShotID
	g, err := PrepareLocalGeneration(root, projectID, in)
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	sum := sha256.Sum256(payload)
	arch, err := ArchiveLocalResult(root, projectID, g.GenerationID, "", "video/mp4", bytes.NewReader(payload), int64(len(payload)), hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}
	if durationSec != nil {
		hnEditorialTamper(t, root, "results", arch.ResultID, func(m map[string]any) {
			m["duration"] = *durationSec
		})
	}
	c, err := EnsureCandidateForArchivedResult(root, projectID, s.ShotID, arch.ResultID, "cand-"+nodeID)
	if err != nil {
		t.Fatalf("EnsureCandidateForArchivedResult: %v", err)
	}
	if _, err = SelectLocalCandidate(root, projectID, s.ShotID, c.CandidateID); err != nil {
		t.Fatalf("SelectLocalCandidate: %v", err)
	}
	if _, err = AddLocalSequenceItem(root, projectID, "main", c.CandidateID); err != nil {
		t.Fatalf("AddLocalSequenceItem: %v", err)
	}
	return arch.ResultID
}

func TestListHNHandoffsNonexistentProjectReadOnly(t *testing.T) {
	root := t.TempDir()
	resp, err := ListHNHandoffs(root, "nonexistent-proj")
	if err != nil {
		t.Fatalf("ListHNHandoffs nonexistent: %v", err)
	}
	if resp.ProjectID != "nonexistent-proj" || len(resp.Handoffs) != 0 || resp.Handoffs == nil {
		t.Fatalf("unexpected response: %+v", resp)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("ListHNHandoffs must not create directories, entries=%v err=%v", entries, err)
	}
	if _, err := ListHNHandoffs(root, "../escape"); !errors.Is(err, ErrHNHandoffInput) {
		t.Fatalf("expected ErrHNHandoffInput for invalid projectId, got %v", err)
	}
}

func TestCreateHNJianyingDraftValidationAndEmptySequence(t *testing.T) {
	root := t.TempDir()
	projectID := "proj-handoff-val"

	// Invalid projectId
	if _, err := CreateHNJianyingDraft(context.Background(), root, "../escape", HNCreateJianyingDraftInput{}); !errors.Is(err, ErrHNHandoffInput) {
		t.Fatalf("expected ErrHNHandoffInput for bad projectId, got %v", err)
	}
	// Invalid aspectRatio
	if _, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{AspectRatio: "4:3"}); !errors.Is(err, ErrHNHandoffInput) {
		t.Fatalf("expected ErrHNHandoffInput for bad aspectRatio, got %v", err)
	}
	// Invalid draftName (path separator, control char, > 80 runes)
	for _, badName := range []string{"bad/name", `bad\name`, "bad:name", "bad*name", "bad\nname", strings.Repeat("字", 81)} {
		if _, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{DraftName: badName}); !errors.Is(err, ErrHNHandoffInput) {
			t.Fatalf("expected ErrHNHandoffInput for draftName %q, got %v", badName, err)
		}
	}
	// Nonexistent project -> ErrHNHandoffNotFound
	if _, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{DraftName: "Valid"}); !errors.Is(err, ErrHNHandoffNotFound) {
		t.Fatalf("expected ErrHNHandoffNotFound, got %v", err)
	}

	// Empty project -> ErrHNHandoffEmptySequence
	w, err := foundation.Open(root, projectID)
	if err != nil {
		t.Fatalf("foundation.Open: %v", err)
	}
	w.Close()
	if _, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{}); !errors.Is(err, ErrHNHandoffEmptySequence) {
		t.Fatalf("expected ErrHNHandoffEmptySequence, got %v", err)
	}
}

func TestCreateHNJianyingDraftMultiShotAndManifestIsolation(t *testing.T) {
	root := t.TempDir()
	projectID := "test"

	d1 := 3.5
	clip1 := []byte("clip-one-payload-bytes-0001")
	clip2 := []byte("clip-two-payload-bytes-0002")
	res1 := addSyntheticClipToMainSequence(t, root, projectID, "node-a", clip1, &d1)
	res2 := addSyntheticClipToMainSequence(t, root, projectID, "node-b", clip2, nil) // fallback 5s

	// Seed a sentinel file under exports/commands-v1/ to verify we never touch it.
	cmdV1Dir := filepath.Join(root, projectID, "exports", "commands-v1")
	if err := os.MkdirAll(cmdV1Dir, 0700); err != nil {
		t.Fatalf("MkdirAll commands-v1: %v", err)
	}
	sentinelPath := filepath.Join(cmdV1Dir, "sentinel.txt")
	sentinelBody := []byte("do-not-touch-commands-v1")
	if err := os.WriteFile(sentinelPath, sentinelBody, 0600); err != nil {
		t.Fatalf("WriteFile sentinel: %v", err)
	}

	// Force ffmpeg unavailable to verify graceful degradation.
	prevResolver := hnResolveFFmpegExecutable
	hnResolveFFmpegExecutable = func() (string, bool) { return "", false }
	t.Cleanup(func() { hnResolveFFmpegExecutable = prevResolver })

	summary, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{
		DraftName:       "测试短片",
		AspectRatio:     "9:16",
		IncludeRoughCut: true,
	})
	if err != nil {
		t.Fatalf("CreateHNJianyingDraft: %v", err)
	}
	if summary.ProjectID != projectID || summary.DraftName != "测试短片" || summary.AspectRatio != "9:16" {
		t.Fatalf("unexpected summary identity: %+v", summary)
	}
	if summary.ItemCount != 2 || !summary.DurationEstimated || summary.TotalDurationSeconds != 8.5 {
		t.Fatalf("unexpected duration/count summary: %+v", summary)
	}
	if summary.RoughCutGenerated || summary.RoughCutNote != "FFMPEG_UNAVAILABLE" {
		t.Fatalf("expected graceful FFMPEG_UNAVAILABLE degradation, got %+v", summary)
	}

	// Verify handoff-manifest.json and HTTP summary never leak host root path.
	manifestAbs := filepath.Join(root, projectID, filepath.FromSlash(summary.DraftRelativePath), hnHandoffManifestFile)
	manifestRaw, err := os.ReadFile(manifestAbs)
	if err != nil {
		t.Fatalf("ReadFile manifest: %v", err)
	}
	escapedRoot := strings.ReplaceAll(root, `\`, `\\`)
	if strings.Contains(string(manifestRaw), filepath.ToSlash(root)) || strings.Contains(string(manifestRaw), root) || strings.Contains(string(manifestRaw), escapedRoot) {
		t.Fatalf("manifest leaked host root path: %s", string(manifestRaw))
	}

	// Verify draft_content.json structure and exact microseconds.
	contentAbs := filepath.Join(root, projectID, filepath.FromSlash(summary.DraftContentRelativePath))
	contentRaw, err := os.ReadFile(contentAbs)
	if err != nil {
		t.Fatalf("ReadFile draft_content.json: %v", err)
	}
	var content hnJianyingDraftContent
	if err := json.Unmarshal(contentRaw, &content); err != nil {
		t.Fatalf("Unmarshal draft_content.json: %v", err)
	}
	if content.CanvasConfig.Width != 1080 || content.CanvasConfig.Height != 1920 || content.CanvasConfig.Ratio != "9:16" {
		t.Fatalf("unexpected canvas_config: %+v", content.CanvasConfig)
	}
	if content.Duration != 8_500_000 || content.FPS != 30 {
		t.Fatalf("unexpected duration/fps: dur=%d fps=%d", content.Duration, content.FPS)
	}
	if len(content.Materials.Videos) != 2 || len(content.Tracks) != 1 || len(content.Tracks[0].Segments) != 2 {
		t.Fatalf("unexpected materials/tracks: %+v", content)
	}
	v1, v2 := content.Materials.Videos[0], content.Materials.Videos[1]
	s1, s2 := content.Tracks[0].Segments[0], content.Tracks[0].Segments[1]
	if v1.Duration != 3_500_000 || v2.Duration != 5_000_000 || v1.Type != "video" || v2.Type != "video" {
		t.Fatalf("unexpected video materials: %+v %+v", v1, v2)
	}
	if s1.MaterialID != v1.ID || s1.TargetTimerange.Start != 0 || s1.TargetTimerange.Duration != 3_500_000 ||
		s2.MaterialID != v2.ID || s2.TargetTimerange.Start != 3_500_000 || s2.TargetTimerange.Duration != 5_000_000 {
		t.Fatalf("segments not contiguous or mismatched: s1=%+v s2=%+v", s1, s2)
	}
	// Verify published clip absolute paths exist and match exact bytes.
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		canonRoot = root
	}
	expectedClip1 := filepath.Join(canonRoot, projectID, filepath.FromSlash(summary.DraftRelativePath), "media", "001_"+res1+".mp4")
	expectedClip2 := filepath.Join(canonRoot, projectID, filepath.FromSlash(summary.DraftRelativePath), "media", "002_"+res2+".mp4")
	if v1.Path != filepath.ToSlash(expectedClip1) || v2.Path != filepath.ToSlash(expectedClip2) {
		t.Fatalf("material paths do not match published paths: got=(%q, %q) want=(%q, %q)", v1.Path, v2.Path, filepath.ToSlash(expectedClip1), filepath.ToSlash(expectedClip2))
	}
	got1, err := os.ReadFile(expectedClip1)
	if err != nil || !bytes.Equal(got1, clip1) {
		t.Fatalf("clip1 mismatch: err=%v len=%d", err, len(got1))
	}
	got2, err := os.ReadFile(expectedClip2)
	if err != nil || !bytes.Equal(got2, clip2) {
		t.Fatalf("clip2 mismatch: err=%v len=%d", err, len(got2))
	}

	// Verify draft_meta_info.json fields.
	metaAbs := filepath.Join(root, projectID, filepath.FromSlash(summary.DraftMetaRelativePath))
	metaRaw, err := os.ReadFile(metaAbs)
	if err != nil {
		t.Fatalf("ReadFile draft_meta_info.json: %v", err)
	}
	var meta hnJianyingDraftMetaInfo
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatalf("Unmarshal draft_meta_info.json: %v", err)
	}
	if meta.DraftID != summary.HandoffID || meta.DraftName != "测试短片" || meta.TmDraftCreate <= 0 || meta.TmDraftModified != meta.TmDraftCreate {
		t.Fatalf("unexpected draft_meta_info.json: %+v", meta)
	}

	// Verify commands-v1 is completely untouched.
	gotSentinel, err := os.ReadFile(sentinelPath)
	if err != nil || !bytes.Equal(gotSentinel, sentinelBody) {
		t.Fatalf("exports/commands-v1 was modified: err=%v body=%q", err, string(gotSentinel))
	}

	// Verify ListHNHandoffs returns the draft and skips staging & corrupt manifest dirs.
	stagingDir := filepath.Join(root, projectID, "exports", "jianying-drafts", ".staging-leftover")
	if err := os.MkdirAll(stagingDir, 0700); err != nil {
		t.Fatalf("MkdirAll staging: %v", err)
	}
	corruptDir := filepath.Join(root, projectID, "exports", "jianying-drafts", "corrupt-manifest-id")
	if err := os.MkdirAll(corruptDir, 0700); err != nil {
		t.Fatalf("MkdirAll corrupt: %v", err)
	}
	corruptManifest := `{"handoffId":"corrupt-manifest-id","projectId":"test","aspectRatio":"4:3","itemCount":-1,"totalDurationSeconds":-5,"draftRelativePath":""}`
	if err := os.WriteFile(filepath.Join(corruptDir, hnHandoffManifestFile), []byte(corruptManifest), 0600); err != nil {
		t.Fatalf("WriteFile corrupt manifest: %v", err)
	}
	listResp, err := ListHNHandoffs(root, projectID)
	if err != nil {
		t.Fatalf("ListHNHandoffs: %v", err)
	}
	if listResp.FFmpegAvailable || len(listResp.Handoffs) != 1 || listResp.Handoffs[0].HandoffID != summary.HandoffID {
		t.Fatalf("unexpected listResp: %+v", listResp)
	}

	// Verify OpenHNRoughCutMedia returns ErrHNHandoffNotFound when rough-cut wasn't generated.
	if _, _, _, err := OpenHNRoughCutMedia(root, projectID, summary.HandoffID); !errors.Is(err, ErrHNHandoffNotFound) {
		t.Fatalf("expected ErrHNHandoffNotFound for missing rough-cut, got %v", err)
	}
}

func TestCreateHNJianyingDraftRoughCutWithFFmpegAndOpenMedia(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed on host")
	}

	tmpMedia := t.TempDir()
	makeClip := func(name, color string) []byte {
		out := filepath.Join(tmpMedia, name)
		cmd := exec.Command(ffmpegBin,
			"-y", "-f", "lavfi", "-i", "color=c="+color+":s=160x90:d=0.5",
			"-pix_fmt", "yuv420p", "-c:v", "libx264", "-movflags", "+faststart", out,
		)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate synthetic mp4 %s: %v out=%s", name, err, string(b))
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("ReadFile %s: %v", out, err)
		}
		return data
	}

	root := t.TempDir()
	projectID := "test"
	d := 0.5
	addSyntheticClipToMainSequence(t, root, projectID, "node-rc-1", makeClip("c1.mp4", "red"), &d)
	addSyntheticClipToMainSequence(t, root, projectID, "node-rc-2", makeClip("c2.mp4", "blue"), &d)

	summary, err := CreateHNJianyingDraft(context.Background(), root, projectID, HNCreateJianyingDraftInput{
		AspectRatio:     "1:1",
		IncludeRoughCut: true,
	})
	if err != nil {
		t.Fatalf("CreateHNJianyingDraft with ffmpeg: %v", err)
	}
	if summary.DraftName != hnHandoffDefaultDraftName {
		t.Fatalf("expected default draft name %q, got %q", hnHandoffDefaultDraftName, summary.DraftName)
	}
	if !summary.RoughCutGenerated || summary.RoughCutByteLength <= 0 || !hnHash.MatchString(summary.RoughCutSHA256) || summary.RoughCutRelativePath == "" {
		t.Fatalf("expected generated rough-cut preview, got %+v", summary)
	}
	// concat.txt must be cleaned up.
	concatPath := filepath.Join(root, projectID, filepath.FromSlash(summary.DraftRelativePath), hnHandoffConcatListFile)
	if _, err := os.Stat(concatPath); !os.IsNotExist(err) {
		t.Fatalf("concat.txt must be removed after rough-cut, stat err=%v", err)
	}

	f, size, mimeType, err := OpenHNRoughCutMedia(root, projectID, summary.HandoffID)
	if err != nil {
		t.Fatalf("OpenHNRoughCutMedia: %v", err)
	}
	defer f.Close()
	if mimeType != "video/mp4" || size != summary.RoughCutByteLength {
		t.Fatalf("unexpected open media metadata: mime=%q size=%d want=%d", mimeType, size, summary.RoughCutByteLength)
	}
	data, err := io.ReadAll(f)
	if err != nil || int64(len(data)) != size {
		t.Fatalf("read rough-cut media: err=%v len=%d", err, len(data))
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != summary.RoughCutSHA256 {
		t.Fatalf("rough-cut sha256 mismatch")
	}
}
