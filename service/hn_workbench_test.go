package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

func TestGetHNWorkbenchSnapshotReadOnlyRecoveryAndIsolation(t *testing.T) {
	root := t.TempDir()

	// 1. Nonexistent project returns Exists=false without creating directories on disk.
	missing, err := GetHNWorkbenchSnapshot(root, "canvas-missing-proj")
	if err != nil || missing.Exists || len(missing.Shots) != 0 || missing.References == nil || len(missing.References) != 0 {
		t.Fatalf("expected empty non-existent snapshot with initialized references slice, got err=%v snap=%+v", err, missing)
	}
	if _, statErr := os.Stat(filepath.Join(root, "canvas-missing-proj")); !os.IsNotExist(statErr) {
		t.Fatalf("read-only workbench query must not create directories on disk")
	}

	// 2. Invalid project ID rejected.
	if _, err := GetHNWorkbenchSnapshot(root, "../escape"); !errors.Is(err, ErrHNProviderPreflight) {
		t.Fatalf("expected ErrHNProviderPreflight for invalid project ID, got %v", err)
	}

	// 3. Populate project across Shot -> Generation -> Local Archive -> Candidate -> Select -> Main Sequence,
	//    plus an unrelated in-flight SUBMITTING generation (must NOT be reconciled by workbench read!).
	projectID := "canvas-workbench-p1"
	shot, err := EnsureShotForSourceNode(root, projectID, "node-shot-1", "Opening Shot")
	if err != nil {
		t.Fatalf("EnsureShotForSourceNode: %v", err)
	}
	gen, err := PrepareLocalGeneration(root, projectID, HNGenerationPrepareInput{
		NodeID:         "node-shot-1",
		ShotID:         shot.ShotID,
		PromptSnapshot: "Sunrise over mountains",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	mp4 := validTestMP4Bytes()
	sum := sha256.Sum256(mp4)
	arch, err := ArchiveLocalResult(root, projectID, gen.GenerationID, "", "video/mp4", bytes.NewReader(mp4), int64(len(mp4)), hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}
	cand, err := EnsureCandidateForArchivedResult(root, projectID, shot.ShotID, arch.ResultID, "Take 1")
	if err != nil {
		t.Fatalf("EnsureCandidateForArchivedResult: %v", err)
	}
	if _, err := SelectLocalCandidate(root, projectID, shot.ShotID, cand.CandidateID); err != nil {
		t.Fatalf("SelectLocalCandidate: %v", err)
	}
	if _, err := AddLocalSequenceItem(root, projectID, "main", cand.CandidateID); err != nil {
		t.Fatalf("AddLocalSequenceItem: %v", err)
	}

	// Add a second generation stuck in SUBMITTING to prove GetHNWorkbenchSnapshot never reconciles it.
	genSubmitting, err := PrepareLocalGeneration(root, projectID, HNGenerationPrepareInput{
		NodeID:         "node-shot-2",
		ShotID:         shot.ShotID,
		PromptSnapshot: "Second shot in progress",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration 2: %v", err)
	}
	wMut, err := foundation.OpenExisting(root, projectID, false)
	if err != nil {
		t.Fatalf("OpenExisting rw: %v", err)
	}
	if _, _, err := wMut.BeginSubmission(genSubmitting.GenerationID); err != nil {
		wMut.Close()
		t.Fatalf("BeginSubmission: %v", err)
	}
	wMut.Close()

	// Simulate fresh backend restart: read full project snapshot strictly read-only.
	snap, err := GetHNWorkbenchSnapshot(root, projectID)
	if err != nil {
		t.Fatalf("GetHNWorkbenchSnapshot: %v", err)
	}
	if !snap.Exists || len(snap.Shots) != 1 || len(snap.Generations) != 2 || len(snap.Results) != 1 || len(snap.Candidates) != 1 || len(snap.MainSequence) != 1 {
		t.Fatalf("unexpected workbench snapshot counts: %+v", snap)
	}
	if !snap.Candidates[0].Selected || snap.Results[0].SHA256 != hex.EncodeToString(sum[:]) || snap.MainSequence[0].CandidateID != cand.CandidateID {
		t.Fatalf("unexpected workbench snapshot contents: %+v", snap)
	}

	// Verify unrelated SUBMITTING generation was NOT downgraded to SUBMISSION_UNKNOWN.
	foundSubmitting := false
	for _, g := range snap.Generations {
		if g.ID == genSubmitting.GenerationID && g.SubmissionState == "SUBMITTING" {
			foundSubmitting = true
		}
	}
	if !foundSubmitting {
		t.Fatalf("read-only workbench query must preserve unrelated SUBMITTING generation: %+v", snap.Generations)
	}

	// 4. Corrupted SQLite file in an existing project returns an integrity error rather than Exists=false.
	corruptProject := "canvas-workbench-corrupt"
	corruptMetaDir := filepath.Join(root, corruptProject, "metadata")
	if err := os.MkdirAll(corruptMetaDir, 0700); err != nil {
		t.Fatalf("mkdir corrupt project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptMetaDir, "hn-extension.sqlite"), []byte("not-a-valid-sqlite-database"), 0600); err != nil {
		t.Fatalf("write corrupt sqlite: %v", err)
	}
	if _, err := GetHNWorkbenchSnapshot(root, corruptProject); !errors.Is(err, foundation.ErrPlacementIntegrity) {
		t.Fatalf("expected ErrPlacementIntegrity for corrupt sqlite, got %v", err)
	}
}

func makeMP4WithDuration(timescale, duration uint32) []byte {
	box := func(t string, p []byte) []byte {
		b := make([]byte, 8+len(p))
		binary.BigEndian.PutUint32(b[0:4], uint32(len(b)))
		copy(b[4:8], t)
		copy(b[8:], p)
		return b
	}
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:16], timescale)
	binary.BigEndian.PutUint32(mvhd[16:20], duration)
	var buf bytes.Buffer
	buf.Write(box("ftyp", []byte("isom\x00\x00\x00\x00isommp42")))
	buf.Write(box("mdat", []byte("video-bytes-0123456789")))
	buf.Write(box("moov", box("mvhd", mvhd)))
	return buf.Bytes()
}

func TestHNWorkbenchReferencesDurationAndMediaResolvers(t *testing.T) {
	root := t.TempDir()
	projectID := "canvas-media-p1"

	img1 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	ref1, err := SnapshotLocalReference(root, projectID, "ref-img-1", "image/png", bytes.NewReader(img1), int64(len(img1)))
	if err != nil {
		t.Fatalf("SnapshotLocalReference 1: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	img2 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 5, 6, 7, 8, 9}
	ref2, err := SnapshotLocalReference(root, projectID, "ref-img-2", "image/png", bytes.NewReader(img2), int64(len(img2)))
	if err != nil {
		t.Fatalf("SnapshotLocalReference 2: %v", err)
	}

	gen, err := PrepareLocalGeneration(root, projectID, HNGenerationPrepareInput{
		NodeID:         "node-vid-1",
		PromptSnapshot: "Test duration & media",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	mp4 := makeMP4WithDuration(1000, 4500)
	sum := sha256.Sum256(mp4)
	arch, err := ArchiveLocalResult(root, projectID, gen.GenerationID, "", "video/mp4", bytes.NewReader(mp4), int64(len(mp4)), hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}

	// Verify snapshot includes references (sorted CreatedAt DESC) and result duration.
	snap, err := GetHNWorkbenchSnapshot(root, projectID)
	if err != nil {
		t.Fatalf("GetHNWorkbenchSnapshot: %v", err)
	}
	if len(snap.References) != 2 || snap.References[0].ID != ref2.ID || snap.References[1].ID != ref1.ID {
		t.Fatalf("unexpected references order/count: %+v", snap.References)
	}
	if len(snap.Results) != 1 || snap.Results[0].DurationSeconds == nil || math.Abs(*snap.Results[0].DurationSeconds-4.5) > 1e-6 {
		t.Fatalf("expected result duration 4.5, got %+v", snap.Results)
	}

	// Verify OpenHNArchivedResultMedia returns exact bytes & mime.
	vf, vsize, _, vmime, err := OpenHNArchivedResultMedia(root, projectID, arch.ResultID)
	if err != nil {
		t.Fatalf("OpenHNArchivedResultMedia: %v", err)
	}
	defer vf.Close()
	gotVideo, err := io.ReadAll(vf)
	if err != nil || vsize != int64(len(mp4)) || vmime != "video/mp4" || !bytes.Equal(gotVideo, mp4) {
		t.Fatalf("unexpected archived video media: err=%v size=%d mime=%q", err, vsize, vmime)
	}

	// Verify OpenHNReferenceImageMedia returns exact bytes & mime.
	rf, rsize, _, rmime, err := OpenHNReferenceImageMedia(root, projectID, ref1.ID)
	if err != nil {
		t.Fatalf("OpenHNReferenceImageMedia: %v", err)
	}
	defer rf.Close()
	gotImg, err := io.ReadAll(rf)
	if err != nil || rsize != int64(len(img1)) || rmime != "image/png" || !bytes.Equal(gotImg, img1) {
		t.Fatalf("unexpected reference image media: err=%v size=%d mime=%q", err, rsize, rmime)
	}

	// Negative cases: bad IDs -> Preflight, missing project/records -> NotFound, non-archived result -> NotFound.
	if _, _, _, _, err := OpenHNArchivedResultMedia(root, "../bad", arch.ResultID); !errors.Is(err, ErrHNProviderPreflight) {
		t.Fatalf("expected ErrHNProviderPreflight for bad projectID, got %v", err)
	}
	if _, _, _, _, err := OpenHNArchivedResultMedia(root, projectID, "bad/id"); !errors.Is(err, ErrHNProviderPreflight) {
		t.Fatalf("expected ErrHNProviderPreflight for bad resultID, got %v", err)
	}
	if _, _, _, _, err := OpenHNReferenceImageMedia(root, "missing-proj", ref1.ID); !errors.Is(err, ErrHNProviderNotFound) {
		t.Fatalf("expected ErrHNProviderNotFound for missing project, got %v", err)
	}
	if _, _, _, _, err := OpenHNReferenceImageMedia(root, projectID, "missing-ref"); !errors.Is(err, ErrHNProviderNotFound) {
		t.Fatalf("expected ErrHNProviderNotFound for missing ref, got %v", err)
	}

	// Create an unarchived result and ensure OpenHNArchivedResultMedia returns NotFound.
	wMut, err := foundation.OpenExisting(root, projectID, false)
	if err != nil {
		t.Fatalf("OpenExisting rw: %v", err)
	}
	unarch, err := wMut.CreateResult(foundation.Result{GenerationID: gen.GenerationID, ResultKind: "video"})
	wMut.Close()
	if err != nil {
		t.Fatalf("CreateResult unarchived: %v", err)
	}
	if _, _, _, _, err := OpenHNArchivedResultMedia(root, projectID, unarch.ID); !errors.Is(err, ErrHNProviderNotFound) {
		t.Fatalf("expected ErrHNProviderNotFound for unarchived result, got %v", err)
	}
}
