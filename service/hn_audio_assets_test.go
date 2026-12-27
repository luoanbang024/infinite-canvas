package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

func makeSyntheticWAVBytes(durationSec float64, sampleRate int) []byte {
	numChannels := 2
	bitsPerSample := 16
	numSamples := int(float64(sampleRate) * durationSec)
	dataSize := numSamples * numChannels * (bitsPerSample / 8)
	byteRate := sampleRate * numChannels * (bitsPerSample / 8)
	blockAlign := numChannels * (bitsPerSample / 8)

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(numChannels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(byteRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

func TestDetectHNAudioMime(t *testing.T) {
	wav := makeSyntheticWAVBytes(0.2, 8000)
	if m, ext, ok := DetectHNAudioMime(wav); !ok || m != "audio/wav" || ext != ".wav" {
		t.Fatalf("expected WAV, got (%q, %q, %v)", m, ext, ok)
	}
	if m, ext, ok := DetectHNAudioMime([]byte("ID3\x03\x00\x00\x00\x00\x00\x00")); !ok || m != "audio/mpeg" || ext != ".mp3" {
		t.Fatalf("expected MP3 ID3, got (%q, %q, %v)", m, ext, ok)
	}
	if m, ext, ok := DetectHNAudioMime([]byte{0xFF, 0xFB, 0x90, 0x00}); !ok || m != "audio/mpeg" || ext != ".mp3" {
		t.Fatalf("expected MP3 frame sync, got (%q, %q, %v)", m, ext, ok)
	}
	if m, ext, ok := DetectHNAudioMime([]byte{0xFF, 0xF1, 0x50, 0x80}); !ok || m != "audio/aac" || ext != ".aac" {
		t.Fatalf("expected AAC ADTS, got (%q, %q, %v)", m, ext, ok)
	}
	if m, ext, ok := DetectHNAudioMime([]byte{0, 0, 0, 20, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0}); !ok || m != "audio/mp4" || ext != ".m4a" {
		t.Fatalf("expected M4A, got (%q, %q, %v)", m, ext, ok)
	}
	if _, _, ok := DetectHNAudioMime([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}); ok {
		t.Fatalf("PNG must be rejected as audio")
	}
	if _, _, ok := DetectHNAudioMime([]byte("hello plain text")); ok {
		t.Fatalf("plain text must be rejected as audio")
	}
}

func TestHNAudioAssetsLifecycleAndReadOnlyList(t *testing.T) {
	root := t.TempDir()
	projectID := "proj-audio-test"

	// 1. Listing a nonexistent project returns empty list and never creates directories.
	listEmpty, err := ListHNAudioAssets(root, projectID)
	if err != nil || len(listEmpty.Assets) != 0 {
		t.Fatalf("expected empty list, got %+v err=%v", listEmpty, err)
	}
	if _, err := os.Stat(filepath.Join(root, projectID)); !os.IsNotExist(err) {
		t.Fatalf("ListHNAudioAssets must not create project dir")
	}

	// 2. Upload on nonexistent project returns ErrHNHandoffNotFound.
	wav := makeSyntheticWAVBytes(1.5, 8000)
	if _, err := UploadHNAudioAsset(context.Background(), root, projectID, "BGM", "bgm.wav", bytes.NewReader(wav), int64(len(wav))); !errors.Is(err, ErrHNHandoffNotFound) {
		t.Fatalf("expected ErrHNHandoffNotFound, got %v", err)
	}

	// 3. Create project workspace and upload WAV with ffprobe disabled to verify pure-Go WAV duration fallback.
	w, err := foundation.Open(root, projectID)
	if err != nil {
		t.Fatalf("foundation.Open: %v", err)
	}
	w.Close()

	prevProbe := hnResolveFFprobeExecutable
	hnResolveFFprobeExecutable = func() (string, bool) { return "", false }
	t.Cleanup(func() { hnResolveFFprobeExecutable = prevProbe })

	asset, err := UploadHNAudioAsset(context.Background(), root, projectID, "海浪配乐", "ocean.wav", bytes.NewReader(wav), int64(len(wav)))
	if err != nil {
		t.Fatalf("UploadHNAudioAsset: %v", err)
	}
	if asset.MimeType != "audio/wav" || asset.ByteLength != int64(len(wav)) || asset.Label != "海浪配乐" {
		t.Fatalf("unexpected asset: %+v", asset)
	}
	if asset.DurationSeconds == nil || *asset.DurationSeconds != 1.5 {
		t.Fatalf("expected pure-Go WAV duration 1.5s, got %+v", asset.DurationSeconds)
	}
	if strings.Contains(asset.RelativePath, root) {
		t.Fatalf("relative path leaked host root: %s", asset.RelativePath)
	}

	// 4. Reject invalid non-audio bytes.
	if _, err := UploadHNAudioAsset(context.Background(), root, projectID, "Bad", "bad.mp3", bytes.NewReader([]byte("not-audio")), 9); !errors.Is(err, ErrHNHandoffInput) {
		t.Fatalf("expected ErrHNHandoffInput for non-audio, got %v", err)
	}

	// 5. List and open media stream.
	listed, err := ListHNAudioAssets(root, projectID)
	if err != nil || len(listed.Assets) != 1 || listed.Assets[0].AudioID != asset.AudioID {
		t.Fatalf("unexpected list: %+v err=%v", listed, err)
	}
	f, sz, mimeType, err := OpenHNAudioAssetMedia(root, projectID, asset.AudioID)
	if err != nil {
		t.Fatalf("OpenHNAudioAssetMedia: %v", err)
	}
	gotBytes, _ := io.ReadAll(f)
	f.Close()
	if sz != int64(len(wav)) || mimeType != "audio/wav" || !bytes.Equal(gotBytes, wav) {
		t.Fatalf("streamed audio mismatch: sz=%d mime=%s len=%d", sz, mimeType, len(gotBytes))
	}

	// 6. Delete and confirm 404.
	if err := DeleteHNAudioAsset(root, projectID, asset.AudioID); err != nil {
		t.Fatalf("DeleteHNAudioAsset: %v", err)
	}
	if _, _, _, err := OpenHNAudioAssetMedia(root, projectID, asset.AudioID); !errors.Is(err, ErrHNHandoffNotFound) {
		t.Fatalf("expected ErrHNHandoffNotFound after delete, got %v", err)
	}
}
