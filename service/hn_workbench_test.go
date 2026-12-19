package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
)

func TestGetHNWorkbenchSnapshotReadOnlyRecoveryAndIsolation(t *testing.T) {
	root := t.TempDir()

	// 1. Nonexistent project returns Exists=false without creating directories on disk.
	missing, err := GetHNWorkbenchSnapshot(root, "canvas-missing-proj")
	if err != nil || missing.Exists || len(missing.Shots) != 0 {
		t.Fatalf("expected empty non-existent snapshot, got err=%v snap=%+v", err, missing)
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
