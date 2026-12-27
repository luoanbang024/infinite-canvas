package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

const (
	hnAudioAssetsRelDir          = "exports/audio-assets"
	hnAudioAssetManifestFile     = "audio-manifest.json"
	hnAudioAssetMaxBytes         = 32 << 20
	hnAudioAssetMaxManifestBytes = 64 << 10
	hnAudioProbeTimeout          = 10 * time.Second
)

// HNAudioAssetMaxBytes is the maximum upload size for a project audio asset (32 MiB).
const HNAudioAssetMaxBytes int64 = hnAudioAssetMaxBytes

// HNAudioAssetSummary contains strictly project-relative paths and non-secret audio metadata.
type HNAudioAssetSummary struct {
	AudioID         string   `json:"audioId"`
	ProjectID       string   `json:"projectId"`
	Label           string   `json:"label"`
	OriginalName    string   `json:"originalName"`
	MimeType        string   `json:"mimeType"`
	ByteLength      int64    `json:"byteLength"`
	SHA256          string   `json:"sha256"`
	DurationSeconds *float64 `json:"durationSeconds,omitempty"`
	RelativePath    string   `json:"relativePath"`
	CreatedAt       string   `json:"createdAt"`
}

// HNAudioAssetListResponse lists all project audio assets strictly read-only.
type HNAudioAssetListResponse struct {
	ProjectID string                `json:"projectId"`
	Assets    []HNAudioAssetSummary `json:"assets"`
}

// Testable seam for locating ffprobe on the host PATH or alongside ffmpeg.
var hnResolveFFprobeExecutable = func() (string, bool) {
	if p, err := exec.LookPath("ffprobe"); err == nil && strings.TrimSpace(p) != "" {
		return p, true
	}
	if ffmpegBin, ok := hnResolveFFmpegExecutable(); ok {
		dir := filepath.Dir(ffmpegBin)
		for _, candidate := range []string{"ffprobe.exe", "ffprobe"} {
			full := filepath.Join(dir, candidate)
			if info, err := os.Stat(full); err == nil && info.Mode().IsRegular() {
				return full, true
			}
		}
	}
	return "", false
}

// DetectHNAudioMime inspects magic bytes and identifies supported audio container formats.
func DetectHNAudioMime(prefix []byte) (mimeType, ext string, ok bool) {
	if len(prefix) >= 12 && string(prefix[0:4]) == "RIFF" && string(prefix[8:12]) == "WAVE" {
		return "audio/wav", ".wav", true
	}
	if len(prefix) >= 12 && string(prefix[4:8]) == "ftyp" {
		brand := string(prefix[8:12])
		switch brand {
		case "M4A ", "M4B ", "mp42", "isom", "iso2", "dash", "qt  ":
			return "audio/mp4", ".m4a", true
		}
	}
	if len(prefix) >= 3 && string(prefix[0:3]) == "ID3" {
		return "audio/mpeg", ".mp3", true
	}
	// AAC ADTS sync word: 0xFFF with layer bits == 00.
	if len(prefix) >= 2 && prefix[0] == 0xFF && (prefix[1]&0xF6) == 0xF0 {
		return "audio/aac", ".aac", true
	}
	// Raw MPEG audio frame sync (MP3 / Layer I-III): 11-bit sync, valid version (!= 01), valid layer (!= 00).
	if len(prefix) >= 2 && prefix[0] == 0xFF && (prefix[1]&0xE0) == 0xE0 && (prefix[1]&0x18) != 0x08 && (prefix[1]&0x06) != 0x00 {
		return "audio/mpeg", ".mp3", true
	}
	return "", "", false
}

func hnAudioExtForMime(mimeType string) (string, bool) {
	switch mimeType {
	case "audio/wav":
		return ".wav", true
	case "audio/mpeg":
		return ".mp3", true
	case "audio/mp4":
		return ".m4a", true
	case "audio/aac":
		return ".aac", true
	default:
		return "", false
	}
}

func normalizeHNAudioLabel(raw, fallback string) (string, error) {
	label := strings.TrimSpace(raw)
	if label == "" {
		label = strings.TrimSpace(fallback)
	}
	if label == "" {
		label = "音频素材"
	}
	if utf8.RuneCountInString(label) > 80 {
		return "", ErrHNHandoffInput
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f {
			return "", ErrHNHandoffInput
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			return "", ErrHNHandoffInput
		}
	}
	return label, nil
}

func sanitizeHNAudioOriginalName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\:\x00") || utf8.RuneCountInString(name) > 120 {
		return "", ErrHNHandoffInput
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", ErrHNHandoffInput
		}
	}
	return name, nil
}

// probeWAVDurationSeconds parses standard PCM/RIFF WAV headers without external binaries.
func probeWAVDurationSeconds(path string) *float64 {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return nil
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return nil
	}
	var byteRate uint32
	var dataSize uint32
	for i := 0; i < 64; i++ {
		var chunkHdr [8]byte
		if _, err := io.ReadFull(f, chunkHdr[:]); err != nil {
			break
		}
		id := string(chunkHdr[0:4])
		size := binary.LittleEndian.Uint32(chunkHdr[4:8])
		switch id {
		case "fmt ":
			if size >= 16 && size <= 1024 {
				buf := make([]byte, size)
				if _, err := io.ReadFull(f, buf); err != nil {
					return nil
				}
				byteRate = binary.LittleEndian.Uint32(buf[8:12])
			} else {
				if _, err := f.Seek(int64(size), io.SeekCurrent); err != nil {
					return nil
				}
			}
		case "data":
			dataSize = size
			if byteRate > 0 && dataSize > 0 {
				sec := math.Round((float64(dataSize)/float64(byteRate))*1000) / 1000
				if sec > 0 && !math.IsNaN(sec) && !math.IsInf(sec, 0) {
					return &sec
				}
			}
			return nil
		default:
			skip := int64(size)
			if skip%2 == 1 {
				skip++
			}
			if _, err := f.Seek(skip, io.SeekCurrent); err != nil {
				return nil
			}
		}
		if id == "fmt " && size%2 == 1 {
			if _, err := f.Seek(1, io.SeekCurrent); err != nil {
				return nil
			}
		}
	}
	return nil
}

type hnFFprobeInfo struct {
	HasVideo        bool
	HasAudio        bool
	DurationSeconds *float64
}

func probeHNMediaWithFFprobe(ctx context.Context, path string) hnFFprobeInfo {
	ffprobeBin, ok := hnResolveFFprobeExecutable()
	if !ok {
		return hnFFprobeInfo{}
	}
	runCtx, cancel := context.WithTimeout(ctx, hnAudioProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(
		runCtx,
		ffprobeBin,
		"-v", "error",
		"-show_entries", "stream=codec_type:format=duration",
		"-of", "json",
		"-i", path,
	)
	cmd.Stdin = bytes.NewReader(nil)
	var stdout cappedBuffer
	stdout.limit = 64 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return hnFFprobeInfo{}
	}
	var parsed struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if json.Unmarshal(stdout.Bytes(), &parsed) != nil {
		return hnFFprobeInfo{}
	}
	var info hnFFprobeInfo
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			info.HasVideo = true
		case "audio":
			info.HasAudio = true
		}
	}
	if durStr := strings.TrimSpace(parsed.Format.Duration); durStr != "" {
		if sec, err := strconv.ParseFloat(durStr, 64); err == nil && !math.IsNaN(sec) && !math.IsInf(sec, 0) && sec > 0 {
			rounded := math.Round(sec*1000) / 1000
			if rounded > 0 {
				info.DurationSeconds = &rounded
			}
		}
	}
	return info
}

type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	rem := c.limit - c.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = c.buf.Write(p[:rem])
		} else {
			_, _ = c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) Bytes() []byte {
	return c.buf.Bytes()
}

func probeHNAudioDurationSeconds(ctx context.Context, path, mimeType string) *float64 {
	if info := probeHNMediaWithFFprobe(ctx, path); info.DurationSeconds != nil {
		return info.DurationSeconds
	}
	if mimeType == "audio/wav" {
		return probeWAVDurationSeconds(path)
	}
	if mimeType == "audio/mp4" {
		if dur, err := foundation.ProbeMP4DurationSeconds(path); err == nil && dur != nil {
			return dur
		}
	}
	return nil
}

func readHNAudioAssetManifest(path, expectedProjectID, expectedAudioID string) (HNAudioAssetSummary, bool) {
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() <= 0 || linfo.Size() > hnAudioAssetMaxManifestBytes {
		return HNAudioAssetSummary{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return HNAudioAssetSummary{}, false
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() <= 0 || finfo.Size() > hnAudioAssetMaxManifestBytes || !os.SameFile(linfo, finfo) {
		return HNAudioAssetSummary{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, hnAudioAssetMaxManifestBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > hnAudioAssetMaxManifestBytes {
		return HNAudioAssetSummary{}, false
	}
	var m HNAudioAssetSummary
	if json.Unmarshal(raw, &m) != nil {
		return HNAudioAssetSummary{}, false
	}
	if m.ProjectID != expectedProjectID || m.AudioID != expectedAudioID || !validHNReferenceName(m.AudioID) {
		return HNAudioAssetSummary{}, false
	}
	ext, ok := hnAudioExtForMime(m.MimeType)
	if !ok {
		return HNAudioAssetSummary{}, false
	}
	expectedRel := hnAudioAssetsRelDir + "/" + expectedAudioID + "/audio" + ext
	if strings.TrimSpace(m.Label) == "" || strings.TrimSpace(m.OriginalName) == "" || strings.TrimSpace(m.CreatedAt) == "" ||
		m.ByteLength <= 0 || m.ByteLength > hnAudioAssetMaxBytes || !hnHash.MatchString(m.SHA256) || m.RelativePath != expectedRel {
		return HNAudioAssetSummary{}, false
	}
	if m.DurationSeconds != nil && (math.IsNaN(*m.DurationSeconds) || math.IsInf(*m.DurationSeconds, 0) || *m.DurationSeconds <= 0) {
		return HNAudioAssetSummary{}, false
	}
	return m, true
}

// ListHNAudioAssets lists all published project audio assets strictly read-only.
func ListHNAudioAssets(root, projectID string) (HNAudioAssetListResponse, error) {
	if !validHNReferenceName(projectID) {
		return HNAudioAssetListResponse{}, ErrHNHandoffInput
	}
	empty := HNAudioAssetListResponse{
		ProjectID: projectID,
		Assets:    []HNAudioAssetSummary{},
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
			return HNAudioAssetListResponse{}, ErrHNHandoffInput
		}
		return HNAudioAssetListResponse{}, err
	}
	defer w.Close()

	assetsDir, err := w.Resolve(hnAudioAssetsRelDir)
	if err != nil {
		return empty, nil
	}
	dinfo, err := os.Lstat(assetsDir)
	if err != nil || !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return empty, nil
	}
	entries, err := os.ReadDir(assetsDir)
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
		subDir := filepath.Join(assetsDir, name)
		sinfo, err := os.Lstat(subDir)
		if err != nil || !sinfo.IsDir() || sinfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		manifestPath, err := w.Resolve(hnAudioAssetsRelDir + "/" + name + "/" + hnAudioAssetManifestFile)
		if err != nil {
			continue
		}
		if m, ok := readHNAudioAssetManifest(manifestPath, projectID, name); ok {
			out.Assets = append(out.Assets, m)
		}
	}

	sort.Slice(out.Assets, func(i, j int) bool {
		if out.Assets[i].CreatedAt != out.Assets[j].CreatedAt {
			return out.Assets[i].CreatedAt > out.Assets[j].CreatedAt
		}
		return out.Assets[i].AudioID < out.Assets[j].AudioID
	})
	return out, nil
}

// UploadHNAudioAsset validates and atomically stores a local audio asset under exports/audio-assets/<audioId>/.
func UploadHNAudioAsset(ctx context.Context, root, projectID, label, originalName string, content io.Reader, declaredSize int64) (HNAudioAssetSummary, error) {
	if !validHNReferenceName(projectID) || content == nil || declaredSize <= 0 || declaredSize > hnAudioAssetMaxBytes {
		return HNAudioAssetSummary{}, ErrHNHandoffInput
	}
	cleanName, err := sanitizeHNAudioOriginalName(originalName)
	if err != nil {
		return HNAudioAssetSummary{}, ErrHNHandoffInput
	}
	fallbackLabel := strings.TrimSuffix(cleanName, filepath.Ext(cleanName))
	cleanLabel, err := normalizeHNAudioLabel(label, fallbackLabel)
	if err != nil {
		return HNAudioAssetSummary{}, ErrHNHandoffInput
	}
	if strings.TrimSpace(root) == "" {
		return HNAudioAssetSummary{}, ErrHNHandoffNotFound
	}

	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return HNAudioAssetSummary{}, ErrHNHandoffNotFound
		}
		if errors.Is(err, foundation.ErrPlacementInput) {
			return HNAudioAssetSummary{}, ErrHNHandoffInput
		}
		return HNAudioAssetSummary{}, err
	}
	defer w.Close()

	var prefix [512]byte
	n, readErr := io.ReadFull(content, prefix[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return HNAudioAssetSummary{}, readErr
	}
	if n == 0 {
		return HNAudioAssetSummary{}, ErrHNHandoffInput
	}
	mimeType, ext, ok := DetectHNAudioMime(prefix[:n])
	if !ok {
		return HNAudioAssetSummary{}, ErrHNHandoffInput
	}

	assetsDir, err := w.Resolve(hnAudioAssetsRelDir)
	if err != nil {
		return HNAudioAssetSummary{}, foundation.ErrPlacementIntegrity
	}
	if err := os.MkdirAll(assetsDir, 0700); err != nil {
		return HNAudioAssetSummary{}, err
	}
	dinfo, err := os.Lstat(assetsDir)
	if err != nil || !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return HNAudioAssetSummary{}, foundation.ErrPlacementIntegrity
	}

	audioID := uuid.NewString()
	stagingDir := filepath.Join(assetsDir, hnHandoffStagingPrefix+audioID)
	finalDir := filepath.Join(assetsDir, audioID)
	if err := os.Mkdir(stagingDir, 0700); err != nil {
		return HNAudioAssetSummary{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	mediaFileName := "audio" + ext
	dstPath := filepath.Join(stagingDir, mediaFileName)
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return HNAudioAssetSummary{}, err
	}

	hasher := sha256.New()
	multi := io.MultiWriter(dst, hasher)
	combined := io.MultiReader(bytes.NewReader(prefix[:n]), content)
	written, copyErr := io.Copy(multi, io.LimitReader(combined, hnAudioAssetMaxBytes+1))
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil {
		return HNAudioAssetSummary{}, copyErr
	}
	if syncErr != nil {
		return HNAudioAssetSummary{}, syncErr
	}
	if closeErr != nil {
		return HNAudioAssetSummary{}, closeErr
	}
	if written <= 0 || written > hnAudioAssetMaxBytes || written != declaredSize {
		return HNAudioAssetSummary{}, ErrHNHandoffInput
	}

	if _, probeOK := hnResolveFFprobeExecutable(); probeOK {
		probeInfo := probeHNMediaWithFFprobe(ctx, dstPath)
		if probeInfo.HasVideo && !probeInfo.HasAudio {
			return HNAudioAssetSummary{}, ErrHNHandoffInput
		}
	}
	dur := probeHNAudioDurationSeconds(ctx, dstPath, mimeType)
	relPath := hnAudioAssetsRelDir + "/" + audioID + "/" + mediaFileName
	summary := HNAudioAssetSummary{
		AudioID:         audioID,
		ProjectID:       projectID,
		Label:           cleanLabel,
		OriginalName:    cleanName,
		MimeType:        mimeType,
		ByteLength:      written,
		SHA256:          hex.EncodeToString(hasher.Sum(nil)),
		DurationSeconds: dur,
		RelativePath:    relPath,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := writeHNJSONFile(filepath.Join(stagingDir, hnAudioAssetManifestFile), summary); err != nil {
		return HNAudioAssetSummary{}, err
	}
	if err := os.Rename(stagingDir, finalDir); err != nil {
		return HNAudioAssetSummary{}, err
	}
	published = true
	return summary, nil
}

func resolveHNAudioAssetVerified(w *foundation.Workspace, projectID, audioID string) (HNAudioAssetSummary, string, error) {
	if !validHNReferenceName(audioID) {
		return HNAudioAssetSummary{}, "", ErrHNHandoffInput
	}
	manifestRel := hnAudioAssetsRelDir + "/" + audioID + "/" + hnAudioAssetManifestFile
	manifestPath, err := w.Resolve(manifestRel)
	if err != nil {
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}
	summary, ok := readHNAudioAssetManifest(manifestPath, projectID, audioID)
	if !ok {
		if _, statErr := os.Lstat(manifestPath); os.IsNotExist(statErr) {
			return HNAudioAssetSummary{}, "", ErrHNHandoffNotFound
		}
		return HNAudioAssetSummary{}, "", ErrHNHandoffNotFound
	}
	ext, ok := hnAudioExtForMime(summary.MimeType)
	if !ok {
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}
	expectedRel := hnAudioAssetsRelDir + "/" + audioID + "/audio" + ext
	if summary.RelativePath != expectedRel {
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}
	absPath, err := w.Resolve(expectedRel)
	if err != nil {
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}
	return summary, absPath, nil
}

// OpenHNAudioAssetMedia opens a verified audio asset strictly read-only for loopback streaming.
func OpenHNAudioAssetMedia(root, projectID, audioID string) (*os.File, int64, string, error) {
	if !validHNReferenceName(projectID) || !validHNReferenceName(audioID) {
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

	summary, absPath, err := resolveHNAudioAssetVerified(w, projectID, audioID)
	if err != nil {
		return nil, 0, "", err
	}
	linfo, err := os.Lstat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, "", ErrHNHandoffNotFound
		}
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	if !linfo.Mode().IsRegular() || linfo.Size() != summary.ByteLength || linfo.Size() <= 0 || linfo.Size() > hnAudioAssetMaxBytes {
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	f, err := os.Open(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, "", ErrHNHandoffNotFound
		}
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() != summary.ByteLength || !os.SameFile(linfo, finfo) {
		f.Close()
		return nil, 0, "", foundation.ErrPlacementIntegrity
	}
	return f, finfo.Size(), summary.MimeType, nil
}

// DeleteHNAudioAsset deletes a project audio asset folder under exports/audio-assets/<audioId>.
func DeleteHNAudioAsset(root, projectID, audioID string) error {
	if !validHNReferenceName(projectID) || !validHNReferenceName(audioID) {
		return ErrHNHandoffInput
	}
	if strings.TrimSpace(root) == "" {
		return ErrHNHandoffNotFound
	}
	w, err := foundation.OpenExisting(root, projectID, true)
	if err != nil {
		if errors.Is(err, foundation.ErrPlacementUnavailable) {
			return ErrHNHandoffNotFound
		}
		if errors.Is(err, foundation.ErrPlacementInput) {
			return ErrHNHandoffInput
		}
		return err
	}
	defer w.Close()

	assetsDir, err := w.Resolve(hnAudioAssetsRelDir)
	if err != nil {
		return foundation.ErrPlacementIntegrity
	}
	dinfo, err := os.Lstat(assetsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrHNHandoffNotFound
		}
		return foundation.ErrPlacementIntegrity
	}
	if !dinfo.IsDir() || dinfo.Mode()&os.ModeSymlink != 0 {
		return foundation.ErrPlacementIntegrity
	}

	targetDir, err := w.Resolve(hnAudioAssetsRelDir + "/" + audioID)
	if err != nil {
		return foundation.ErrPlacementIntegrity
	}
	tinfo, err := os.Lstat(targetDir)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrHNHandoffNotFound
		}
		return foundation.ErrPlacementIntegrity
	}
	if !tinfo.IsDir() || tinfo.Mode()&os.ModeSymlink != 0 {
		return foundation.ErrPlacementIntegrity
	}
	return os.RemoveAll(targetDir)
}

func copyVerifiedHNAudioForHandoff(w *foundation.Workspace, projectID, audioID, dstDir, filePrefix string) (HNAudioAssetSummary, string, error) {
	summary, srcPath, err := resolveHNAudioAssetVerified(w, projectID, audioID)
	if err != nil {
		return HNAudioAssetSummary{}, "", err
	}
	ext, ok := hnAudioExtForMime(summary.MimeType)
	if !ok {
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}
	fileName := filePrefix + "_" + summary.AudioID + ext
	dstPath := filepath.Join(dstDir, fileName)

	linfo, err := os.Lstat(srcPath)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() != summary.ByteLength {
		return HNAudioAssetSummary{}, "", ErrHNHandoffNotFound
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return HNAudioAssetSummary{}, "", ErrHNHandoffNotFound
	}
	defer src.Close()
	finfo, err := src.Stat()
	if err != nil || !finfo.Mode().IsRegular() || finfo.Size() != summary.ByteLength || !os.SameFile(linfo, finfo) {
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return HNAudioAssetSummary{}, "", err
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dst, hasher), io.LimitReader(src, summary.ByteLength+1))
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(dstPath)
		if copyErr != nil {
			return HNAudioAssetSummary{}, "", copyErr
		}
		if syncErr != nil {
			return HNAudioAssetSummary{}, "", syncErr
		}
		return HNAudioAssetSummary{}, "", closeErr
	}
	if written != summary.ByteLength || hex.EncodeToString(hasher.Sum(nil)) != strings.ToLower(summary.SHA256) {
		_ = os.Remove(dstPath)
		return HNAudioAssetSummary{}, "", foundation.ErrPlacementIntegrity
	}
	return summary, fileName, nil
}
