package foundation

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func buildBox(boxType string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], boxType)
	copy(out[8:], payload)
	return out
}

func buildExtendedBox(boxType string, payload []byte) []byte {
	out := make([]byte, 16+len(payload))
	binary.BigEndian.PutUint32(out[0:4], 1)
	copy(out[4:8], boxType)
	binary.BigEndian.PutUint64(out[8:16], uint64(len(out)))
	copy(out[16:], payload)
	return out
}

func buildMvhdV0(timescale, duration uint32) []byte {
	p := make([]byte, 100)
	p[0] = 0
	binary.BigEndian.PutUint32(p[12:16], timescale)
	binary.BigEndian.PutUint32(p[16:20], duration)
	return buildBox("mvhd", p)
}

func buildMvhdV1(timescale uint32, duration uint64) []byte {
	p := make([]byte, 112)
	p[0] = 1
	binary.BigEndian.PutUint32(p[20:24], timescale)
	binary.BigEndian.PutUint64(p[24:32], duration)
	return buildBox("mvhd", p)
}

func buildTestMP4WithMoov(moovPayload []byte, extendedMoov bool) []byte {
	ftyp := buildBox("ftyp", []byte("isom\x00\x00\x00\x00isommp42"))
	mdat := buildBox("mdat", []byte("fake-video-payload-bytes"))
	var moov []byte
	if extendedMoov {
		moov = buildExtendedBox("moov", moovPayload)
	} else {
		moov = buildBox("moov", moovPayload)
	}
	var buf bytes.Buffer
	buf.Write(ftyp)
	buf.Write(mdat)
	buf.Write(moov)
	return buf.Bytes()
}

func TestProbeMP4DurationSeconds(t *testing.T) {
	dir := t.TempDir()

	// 1. Version 0 mvhd (5.0s).
	v0Path := filepath.Join(dir, "v0.mp4")
	v0Data := buildTestMP4WithMoov(buildMvhdV0(1000, 5000), false)
	okay(t, os.WriteFile(v0Path, v0Data, 0600))
	dur, err := ProbeMP4DurationSeconds(v0Path)
	okay(t, err)
	if dur == nil || math.Abs(*dur-5.0) > 1e-6 {
		t.Fatalf("expected 5.0s for v0 mvhd, got %v", dur)
	}

	// 2. Version 0 rounding to 3 decimals (12345 / 10000 = 1.2345 -> 1.235).
	roundPath := filepath.Join(dir, "round.mp4")
	okay(t, os.WriteFile(roundPath, buildTestMP4WithMoov(buildMvhdV0(10000, 12345), false), 0600))
	dur, err = ProbeMP4DurationSeconds(roundPath)
	okay(t, err)
	if dur == nil || math.Abs(*dur-1.235) > 1e-6 {
		t.Fatalf("expected 1.235s rounded, got %v", dur)
	}

	// 3. Version 1 64-bit mvhd (12.5s) inside extended 64-bit size==1 moov box.
	v1Path := filepath.Join(dir, "v1.mp4")
	v1Data := buildTestMP4WithMoov(buildMvhdV1(1000, 12500), true)
	okay(t, os.WriteFile(v1Path, v1Data, 0600))
	dur, err = ProbeMP4DurationSeconds(v1Path)
	okay(t, err)
	if dur == nil || math.Abs(*dur-12.5) > 1e-6 {
		t.Fatalf("expected 12.5s for v1 mvhd, got %v", dur)
	}

	// 4. Box with size==0 extending to EOF containing moov -> mvhd (3.25s).
	eofPath := filepath.Join(dir, "eof.mp4")
	ftyp := buildBox("ftyp", []byte("isom\x00\x00\x00\x00isom"))
	mvhd := buildMvhdV0(1000, 3250)
	moovEOF := make([]byte, 8+len(mvhd))
	binary.BigEndian.PutUint32(moovEOF[0:4], 0) // size == 0 -> extends to EOF
	copy(moovEOF[4:8], "moov")
	copy(moovEOF[8:], mvhd)
	okay(t, os.WriteFile(eofPath, append(ftyp, moovEOF...), 0600))
	dur, err = ProbeMP4DurationSeconds(eofPath)
	okay(t, err)
	if dur == nil || math.Abs(*dur-3.25) > 1e-6 {
		t.Fatalf("expected 3.25s for size==0 moov box, got %v", dur)
	}

	// 5. Minimal ftyp + mdat without moov -> (nil, nil).
	noMoovPath := filepath.Join(dir, "nomoov.mp4")
	noMoov := append(buildBox("ftyp", []byte("isom\x00\x00\x00\x00isom")), buildBox("mdat", []byte("data"))...)
	okay(t, os.WriteFile(noMoovPath, noMoov, 0600))
	dur, err = ProbeMP4DurationSeconds(noMoovPath)
	okay(t, err)
	if dur != nil {
		t.Fatalf("expected nil duration when moov missing, got %v", *dur)
	}

	// 6. Zero timescale and indeterminate duration -> (nil, nil).
	zeroTSPath := filepath.Join(dir, "zerots.mp4")
	okay(t, os.WriteFile(zeroTSPath, buildTestMP4WithMoov(buildMvhdV0(0, 5000), false), 0600))
	dur, err = ProbeMP4DurationSeconds(zeroTSPath)
	okay(t, err)
	if dur != nil {
		t.Fatalf("expected nil duration when timescale==0, got %v", *dur)
	}

	// 7. Corrupt / truncated / invalid-size boxes -> (nil, nil), no panic or hang.
	corruptCases := [][]byte{
		{},
		{0, 0, 0, 0},
		{0, 0, 0, 4, 'f', 't', 'y', 'p'},                         // size < 8
		{0, 0, 0, 1, 'm', 'o', 'o', 'v', 0, 0, 0, 0},             // truncated extended size
		{0, 0, 0, 1, 'm', 'o', 'o', 'v', 0, 0, 0, 0, 0, 0, 0, 4}, // largesize < 16
		{0, 0, 0, 0xff, 'm', 'o', 'o', 'v', 0, 0, 0, 0},          // size beyond EOF
		buildTestMP4WithMoov(buildBox("mvhd", []byte{0, 0, 0, 0}), false),
		buildTestMP4WithMoov(buildBox("mvhd", []byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}), false),
	}
	for i, data := range corruptCases {
		p := filepath.Join(dir, "corrupt-"+string(rune('a'+i))+".mp4")
		okay(t, os.WriteFile(p, data, 0600))
		dur, err = ProbeMP4DurationSeconds(p)
		okay(t, err)
		if dur != nil {
			t.Fatalf("corrupt case %d: expected nil duration, got %v", i, *dur)
		}
	}
}

func TestRunArchivePersistsAndExportsMP4Duration(t *testing.T) {
	w := newWorkspace(t)
	s := makeShot(t, w, "shot-dur")
	g := makeGeneration(t, w, s.ID, "duration probe")
	r := makeResult(t, w, g)

	mp4 := buildTestMP4WithMoov(buildMvhdV0(1000, 5250), false)
	archive(t, w, r, mp4)

	stored := get[Result](t, w, "results", r.ID)
	if stored.DurationSeconds == nil || math.Abs(*stored.DurationSeconds-5.25) > 1e-6 {
		t.Fatalf("expected archived Result.DurationSeconds=5.25, got %v", stored.DurationSeconds)
	}

	c, err := w.CreateCandidate(s.ID, r.ID, "take-1")
	okay(t, err)
	okay(t, w.SelectCandidate(s.ID, c.ID))
	_, err = w.AddSequenceItem("main", c.ID)
	okay(t, err)

	m, err := w.Export("main")
	okay(t, err)
	if len(m.Items) != 1 || m.Items[0].DurationSeconds == nil || math.Abs(*m.Items[0].DurationSeconds-5.25) > 1e-6 {
		t.Fatalf("expected manifest duration=5.25, got %+v", m.Items)
	}

	jsonPath, err := w.Resolve("exports/" + m.ExportID + "/ordered-manifest.json")
	okay(t, err)
	jb, err := os.ReadFile(jsonPath)
	okay(t, err)
	var parsed ExportManifest
	okay(t, json.Unmarshal(jb, &parsed))
	if len(parsed.Items) != 1 || parsed.Items[0].DurationSeconds == nil || math.Abs(*parsed.Items[0].DurationSeconds-5.25) > 1e-6 {
		t.Fatalf("expected ordered-manifest.json duration=5.25, got %+v", parsed.Items)
	}

	csvPath, err := w.Resolve("exports/" + m.ExportID + "/ordered-manifest.csv")
	okay(t, err)
	f, err := os.Open(csvPath)
	okay(t, err)
	rows, err := csv.NewReader(f).ReadAll()
	f.Close()
	okay(t, err)
	if len(rows) != 2 || rows[1][9] != "5.25" {
		t.Fatalf("expected ordered-manifest.csv duration column 5.25, got rows=%v", rows)
	}
}
