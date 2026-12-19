package router

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tigerowo/infinite-canvas/hn/foundation"
	"github.com/tigerowo/infinite-canvas/service"
)

func p1cMinimalPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// p1cValidMP4Bytes constructs a minimal valid ISO-BMFF MP4 payload with unique tag bytes per shot/take
// so http.DetectContentType returns "video/mp4" and each clip has a distinct SHA-256 digest.
func p1cValidMP4Bytes(tag string) []byte {
	ftyp := []byte{
		0x00, 0x00, 0x00, 0x18,
		'f', 't', 'y', 'p',
		'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00,
		'i', 's', 'o', 'm',
		'm', 'p', '4', '1',
	}
	payload := append([]byte("HN-P1C-CLIP-"), []byte(tag)...)
	for len(payload) < 512 {
		payload = append(payload, byte(len(payload)%251))
	}
	mdatLen := uint32(8 + len(payload))
	mdat := []byte{
		byte(mdatLen >> 24), byte(mdatLen >> 16), byte(mdatLen >> 8), byte(mdatLen),
		'm', 'd', 'a', 't',
	}
	out := make([]byte, 0, len(ftyp)+len(mdat)+len(payload))
	out = append(out, ftyp...)
	out = append(out, mdat...)
	out = append(out, payload...)
	return out
}

func p1cSHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func p1cMustString(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key].(string)
	if !ok {
		t.Fatalf("expected string field %q in %+v", key, m)
	}
	return v
}

func p1cMustBool(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	v, ok := m[key].(bool)
	if !ok {
		t.Fatalf("expected bool field %q in %+v", key, m)
	}
	return v
}

func p1cMustFloat(t *testing.T, m map[string]any, key string) float64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("expected numeric field %q in %+v", key, m)
	}
	return v
}

func p1cMustSlice(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v, ok := m[key].([]any)
	if !ok {
		t.Fatalf("expected array field %q in %+v", key, m)
	}
	return v
}

func p1cMustMap(t *testing.T, raw any, label string) map[string]any {
	t.Helper()
	v, ok := raw.(map[string]any)
	if !ok || v == nil {
		t.Fatalf("expected object for %s, got %#v", label, raw)
	}
	return v
}

func p1cAssertNoSecretsOrHostRoot(t *testing.T, label string, raw []byte, root string) {
	t.Helper()
	secretPattern := regexp.MustCompile(`(?i)(authorization|bearer\s|ya29\.|sk-proj-|api[_-]?key|client_secret|refresh_token)`)
	text := string(raw)
	if secretPattern.Match(raw) {
		t.Fatalf("%s must not contain secret/credential literals", label)
	}
	for _, needle := range []string{
		root,
		filepath.ToSlash(root),
		strings.ReplaceAll(root, `\`, `\\`),
		filepath.Base(filepath.Dir(root)),
	} {
		if needle != "" && strings.Contains(text, needle) {
			t.Fatalf("%s must not leak host path fragment %q", label, needle)
		}
	}
}

func p1cDoJSONWithMeta(t *testing.T, r http.Handler, method, path string, body any) (map[string]any, http.Header, []byte) {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s: %v", method, path, err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, reader)
	req.RemoteAddr = "127.0.0.1:23456"
	req.Header.Set("X-HN-Local-Request", "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	rawResp := rec.Body.Bytes()
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s returned %d: %s", method, path, rec.Code, string(rawResp))
	}
	var env struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
		Msg  string         `json:"msg"`
	}
	if err := json.Unmarshal(rawResp, &env); err != nil || env.Code != 0 || env.Data == nil {
		t.Fatalf("%s %s invalid response: err=%v body=%s", method, path, err, string(rawResp))
	}
	return env.Data, rec.Header(), rawResp
}

func p1cDoJSON(t *testing.T, r http.Handler, method, path string, body any) map[string]any {
	t.Helper()
	data, _, _ := p1cDoJSONWithMeta(t, r, method, path, body)
	return data
}

func p1cDoMultipart(t *testing.T, r http.Handler, path string, fields map[string]string, fileField, filename string, fileBytes []byte) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	fw, err := mw.CreateFormFile(fileField, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(fileBytes); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, &buf)
	req.RemoteAddr = "127.0.0.1:23456"
	req.Header.Set("X-HN-Local-Request", "1")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST %s returned %d: %s", path, rec.Code, rec.Body.String())
	}
	var env struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
		Msg  string         `json:"msg"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Code != 0 || env.Data == nil {
		t.Fatalf("POST %s invalid response: err=%v body=%s", path, err, rec.Body.String())
	}
	return env.Data
}

// TestHNP1CFourShotShortFilmAndJianyingHandoff exercises the complete P1-C short-film trial over
// the real Gin router, verifying:
// 1. Local PNG reference freeze (for I2V shot)
// 2. 4 Shots with 5 frozen Generations (including multi-take selection switch on Shot 2)
// 3. 5 atomic MP4 local archives -> Candidates -> Selection -> Main Sequence placement
// 4. Read-only Project Workbench snapshot recovery (Cache-Control: no-store, zero secrets/root leaks, Shot 2 multi-take state)
// 5. Explicit v1 Reorder command permuting the 4 shots to [Shot3, Shot1, Shot4, Shot2]
// 6. Explicit v1 Safe Export Bundle + read-only bundle verification + receipt cross-checks
// 7. On-disk Jianying Pro handoff validation (ordered media/001..004_*.mp4, ordered-manifest.json,
//    ordered-manifest.csv, export-command.json, exact SHA-256 bytes, strict path confinement,
//    zero symlinks, zero stray files, zero secrets/host root leaks)
func TestHNP1CFourShotShortFilmAndJianyingHandoff(t *testing.T) {
	prevMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(prevMode) })

	root := t.TempDir()
	t.Setenv("HN_PROJECTS_ROOT", root)
	r := New()

	projectID := "p1c-short-film-trial-4shots"

	// 1. Freeze a local reference PNG for Shot 2 (I2V).
	refData := p1cDoMultipart(
		t,
		r,
		fmt.Sprintf("/api/hn/projects/%s/references", projectID),
		map[string]string{
			"logicalReferenceId": "ref-character-sheet-01",
			"kind":               "image",
		},
		"file",
		"hero.png",
		p1cMinimalPNGBytes(t),
	)
	refID := p1cMustString(t, refData, "id")
	refHash := p1cMustString(t, refData, "sha256")

	type shotSpec struct {
		nodeID      string
		label       string
		prompt      string
		takes       int
		useRef      bool
		shotID      string
		seqID       string
		takeCandIDs []string
		selCandID   string
		selResID    string
		selBytes    []byte
		selHash     string
	}
	shots := []shotSpec{
		{nodeID: "vid-shot-1", label: "镜1-晨雾山谷开场", prompt: "Wide aerial shot of misty pine valley at dawn", takes: 1},
		{nodeID: "vid-shot-2", label: "镜2-主角特写(参考图)", prompt: "Close-up of traveler turning toward morning sunlight", takes: 2, useRef: true},
		{nodeID: "vid-shot-3", label: "镜3-雨巷追踪转场", prompt: "Tracking shot along wet cobblestone alley with lanterns", takes: 1},
		{nodeID: "vid-shot-4", label: "镜4-日落余晖收尾", prompt: "Golden hour horizon wide shot fading to dusk", takes: 1},
	}

	// 2. Ensure 4 shots, prepare 5 generations, archive 5 MP4 takes, select best take per shot, and place into main sequence.
	for i := range shots {
		s := &shots[i]
		shotResp := p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/shots/ensure", projectID), map[string]any{
			"sourceNodeId": s.nodeID,
			"label":        s.label,
		})
		s.shotID = p1cMustString(t, shotResp, "shotId")

		var lastCandID string
		for take := 1; take <= s.takes; take++ {
			refs := []foundation.ReferenceBinding{}
			if s.useRef {
				refs = append(refs, foundation.ReferenceBinding{
					ReferenceVersionID: refID,
					SHA256:             refHash,
					Role:               "reference",
				})
			}
			prepResp := p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/generations/prepare", projectID), map[string]any{
				"nodeId":            s.nodeID,
				"shotId":            s.shotID,
				"promptSnapshot":    fmt.Sprintf("%s (take %d)", s.prompt, take),
				"model":             "gemini-omni-1.2-flash",
				"parameters":        map[string]any{"size": "16:9", "videoSeconds": "5", "vquality": "720p"},
				"referenceBindings": refs,
				"sourceBaseline":    service.HNGenerationSourceBaseline,
			})
			genID := p1cMustString(t, prepResp, "generationId")

			mp4 := p1cValidMP4Bytes(fmt.Sprintf("shot%d-take%d", i+1, take))
			hexSum := p1cSHA256Hex(mp4)

			archResp := p1cDoMultipart(
				t,
				r,
				fmt.Sprintf("/api/hn/projects/%s/generations/%s/results/local-archive", projectID, genID),
				map[string]string{
					"resultKind": "video",
					"mimeType":   "video/mp4",
					"sha256":     hexSum,
				},
				"file",
				fmt.Sprintf("shot%d_take%d.mp4", i+1, take),
				mp4,
			)
			resID := p1cMustString(t, archResp, "resultId")

			candResp := p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/shots/%s/candidates/ensure", projectID, s.shotID), map[string]any{
				"resultId": resID,
				"label":    fmt.Sprintf("%s-Take%d", s.label, take),
			})
			candID := p1cMustString(t, candResp, "candidateId")
			s.takeCandIDs = append(s.takeCandIDs, candID)
			p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/shots/%s/candidates/%s/select", projectID, s.shotID, candID), map[string]any{})
			lastCandID = candID
			s.selCandID = candID
			s.selResID = resID
			s.selBytes = mp4
			s.selHash = hexSum
		}

		seqResp := p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/sequences/main/items", projectID), map[string]any{
			"candidateId": lastCandID,
		})
		s.seqID = p1cMustString(t, seqResp, "sequenceItemId")
	}

	// 3. Verify read-only Workbench snapshot reflects all 4 shots, 5 generations/results/candidates,
	//    4 mainSequence items, Shot 2 multi-take selection & referenceCount, Cache-Control: no-store, and zero leaks.
	wbBefore, wbHeaders, wbRaw := p1cDoJSONWithMeta(t, r, http.MethodGet, fmt.Sprintf("/api/hn/projects/%s/workbench", projectID), nil)
	if wbHeaders.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on workbench GET, got %q", wbHeaders.Get("Cache-Control"))
	}
	p1cAssertNoSecretsOrHostRoot(t, "workbench GET response", wbRaw, root)

	wbShots := p1cMustSlice(t, wbBefore, "shots")
	wbGens := p1cMustSlice(t, wbBefore, "generations")
	wbResults := p1cMustSlice(t, wbBefore, "results")
	wbCands := p1cMustSlice(t, wbBefore, "candidates")
	wbSeqBefore := p1cMustSlice(t, wbBefore, "mainSequence")
	if !p1cMustBool(t, wbBefore, "exists") ||
		len(wbShots) != 4 ||
		len(wbGens) != 5 ||
		len(wbResults) != 5 ||
		len(wbCands) != 5 ||
		len(wbSeqBefore) != 4 {
		t.Fatalf("unexpected pre-reorder workbench snapshot: %+v", wbBefore)
	}

	// Verify Shot 2 selectedCandidateId == Take 2, Take 1 unselected, Take 2 selected, and referenceCount == 1.
	shot2 := shots[1]
	foundShot2 := false
	for _, raw := range wbShots {
		m := p1cMustMap(t, raw, "workbench shot")
		if p1cMustString(t, m, "id") == shot2.shotID {
			foundShot2 = true
			if got := p1cMustString(t, m, "selectedCandidateId"); got != shot2.selCandID {
				t.Fatalf("Shot 2 selectedCandidateId = %q, want %q", got, shot2.selCandID)
			}
		}
	}
	if !foundShot2 {
		t.Fatalf("Shot 2 %q missing from workbench snapshot", shot2.shotID)
	}
	shot2GenRefsChecked := 0
	for _, raw := range wbGens {
		m := p1cMustMap(t, raw, "workbench generation")
		if p1cMustString(t, m, "shotId") == shot2.shotID {
			shot2GenRefsChecked++
			if rc := p1cMustFloat(t, m, "referenceCount"); rc != 1 {
				t.Fatalf("Shot 2 generation referenceCount = %v, want 1", rc)
			}
		}
	}
	if shot2GenRefsChecked != 2 {
		t.Fatalf("expected 2 Shot 2 generations, got %d", shot2GenRefsChecked)
	}
	candSelected := map[string]bool{}
	for _, raw := range wbCands {
		m := p1cMustMap(t, raw, "workbench candidate")
		candSelected[p1cMustString(t, m, "id")] = p1cMustBool(t, m, "selected")
	}
	if candSelected[shot2.takeCandIDs[0]] || !candSelected[shot2.takeCandIDs[1]] {
		t.Fatalf("Shot 2 multi-take selection mismatch: take1=%v take2=%v", candSelected[shot2.takeCandIDs[0]], candSelected[shot2.takeCandIDs[1]])
	}

	// 4. Initialize Reorder protocol, read current revision, and permute sequence to [Shot3, Shot1, Shot4, Shot2].
	p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/sequences/main/reorder-protocol/initialize", projectID), map[string]any{
		"protocolVersion": 1,
	})
	reorderSnap := p1cDoJSON(t, r, http.MethodGet, fmt.Sprintf("/api/hn/projects/%s/sequences/main/reorder-snapshot", projectID), nil)
	revisionBefore := p1cMustString(t, reorderSnap, "sequenceRevision")
	desiredOrder := []string{shots[2].seqID, shots[0].seqID, shots[3].seqID, shots[1].seqID}
	reorderReceipt := p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/sequences/main/reorder-commands", projectID), map[string]any{
		"protocolVersion":        1,
		"reorderIntentId":        uuid.NewString(),
		"expectedRevision":       revisionBefore,
		"desiredSequenceItemIds": desiredOrder,
	})
	if p1cMustString(t, reorderReceipt, "outcome") != "COMMITTED" {
		t.Fatalf("expected reorder COMMITTED, got %+v", reorderReceipt)
	}
	revisionAfter := p1cMustString(t, reorderReceipt, "appliedRevision")

	// Confirm workbench snapshot reflects the exact reordered 4-shot main sequence.
	wbAfter := p1cDoJSON(t, r, http.MethodGet, fmt.Sprintf("/api/hn/projects/%s/workbench", projectID), nil)
	wbSeq := p1cMustSlice(t, wbAfter, "mainSequence")
	if len(wbSeq) != len(desiredOrder) {
		t.Fatalf("workbench mainSequence length = %d, want %d", len(wbSeq), len(desiredOrder))
	}
	for idx, wantID := range desiredOrder {
		itemMap := p1cMustMap(t, wbSeq[idx], fmt.Sprintf("wbSeq[%d]", idx))
		gotID := p1cMustString(t, itemMap, "id")
		if gotID != wantID {
			t.Fatalf("workbench mainSequence[%d] = %q, want %q", idx, gotID, wantID)
		}
	}

	// 5. Initialize Export protocol, execute Safe Export Bundle, and verify via read-only bundle-verification endpoint.
	p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/sequences/main/export-protocol/initialize", projectID), map[string]any{
		"protocolVersion": 1,
	})
	exportIntentID := uuid.NewString()
	exportStatus := p1cDoJSON(t, r, http.MethodPost, fmt.Sprintf("/api/hn/projects/%s/sequences/main/export-commands", projectID), map[string]any{
		"protocolVersion":        1,
		"exportIntentId":         exportIntentID,
		"expectedRevision":       revisionAfter,
		"orderedSequenceItemIds": desiredOrder,
		"format":                 foundation.ExportFormat,
	})
	if p1cMustString(t, exportStatus, "outcome") != "COMMITTED" {
		t.Fatalf("expected export COMMITTED, got %+v", exportStatus)
	}
	exportID := p1cMustString(t, exportStatus, "exportId")
	receiptObj := p1cMustMap(t, exportStatus["receipt"], "exportStatus.receipt")
	expectedBundleRel := "exports/commands-v1/" + exportID
	if got := p1cMustString(t, receiptObj, "bundleRelativePath"); got != expectedBundleRel {
		t.Fatalf("receipt bundleRelativePath = %q, want %q", got, expectedBundleRel)
	}

	verifyResp := p1cDoJSON(t, r, http.MethodGet, fmt.Sprintf("/api/hn/projects/%s/sequences/main/export-commands/%s/bundle-verification", projectID, exportIntentID), nil)
	if p1cMustString(t, verifyResp, "health") != "VERIFIED" ||
		p1cMustString(t, verifyResp, "projectId") != projectID ||
		p1cMustString(t, verifyResp, "sequenceId") != "main" ||
		p1cMustString(t, verifyResp, "exportIntentId") != exportIntentID ||
		p1cMustString(t, verifyResp, "exportId") != exportID {
		t.Fatalf("unexpected bundle verification payload: %+v", verifyResp)
	}

	// 6. Jianying Pro Handoff On-Disk Bundle Integrity Verification.
	bundleDir := filepath.Join(root, projectID, "exports", "commands-v1", exportID)
	mediaDir := filepath.Join(bundleDir, "media")
	for _, dirPath := range []string{bundleDir, mediaDir} {
		info, err := os.Lstat(dirPath)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("expected real non-symlink directory %s, info=%v err=%v", dirPath, info, err)
		}
	}

	expectedShots := []shotSpec{shots[2], shots[0], shots[3], shots[1]}
	expectedRelFiles := map[string]bool{
		"ordered-manifest.json": true,
		"ordered-manifest.csv":  true,
		"export-command.json":   true,
	}
	for idx, want := range expectedShots {
		expectedRelFiles[fmt.Sprintf("media/%03d_%s.mp4", idx+1, want.selResID)] = true
	}

	// Walk bundleDir to enforce zero symlinks and an exact closed set of expected handoff files.
	observedRelFiles := map[string]bool{}
	if err := filepath.WalkDir(bundleDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			t.Fatalf("handoff bundle must contain zero symlinks, found %s", path)
		}
		if path == bundleDir || path == mediaDir {
			return nil
		}
		if d.IsDir() {
			t.Fatalf("unexpected subdirectory inside handoff bundle: %s", path)
		}
		rel, err := filepath.Rel(bundleDir, path)
		if err != nil {
			return err
		}
		observedRelFiles[filepath.ToSlash(rel)] = true
		return nil
	}); err != nil {
		t.Fatalf("walk bundleDir: %v", err)
	}
	if len(observedRelFiles) != len(expectedRelFiles) {
		t.Fatalf("unexpected file count in handoff bundle: got=%v want=%v", observedRelFiles, expectedRelFiles)
	}
	for rel := range expectedRelFiles {
		if !observedRelFiles[rel] {
			t.Fatalf("missing expected handoff file %q (got=%v)", rel, observedRelFiles)
		}
	}

	// Read and leak-scan the 3 metadata files, and compute their exact SHA-256 digests.
	metaBytes := map[string][]byte{}
	for _, metaFile := range []string{"ordered-manifest.json", "ordered-manifest.csv", "export-command.json"} {
		full := filepath.Join(bundleDir, metaFile)
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("expected regular handoff metadata file %s, err=%v", metaFile, err)
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("read %s: %v", metaFile, err)
		}
		p1cAssertNoSecretsOrHostRoot(t, metaFile, raw, root)
		metaBytes[metaFile] = raw
	}

	actualJSONSHA := p1cSHA256Hex(metaBytes["ordered-manifest.json"])
	actualCSVSHA := p1cSHA256Hex(metaBytes["ordered-manifest.csv"])
	actualMarkerSHA := p1cSHA256Hex(metaBytes["export-command.json"])

	if got := p1cMustString(t, receiptObj, "manifestJsonSHA256"); got != actualJSONSHA {
		t.Fatalf("receipt manifestJsonSHA256 = %q, want %q", got, actualJSONSHA)
	}
	if got := p1cMustString(t, receiptObj, "manifestCsvSHA256"); got != actualCSVSHA {
		t.Fatalf("receipt manifestCsvSHA256 = %q, want %q", got, actualCSVSHA)
	}
	if got := p1cMustString(t, receiptObj, "commandMarkerSHA256"); got != actualMarkerSHA {
		t.Fatalf("receipt commandMarkerSHA256 = %q, want %q", got, actualMarkerSHA)
	}

	// Parse and validate export-command.json completely against the HTTP export command & disk digests.
	var cmdMarker struct {
		ProtocolVersion           int    `json:"protocolVersion"`
		ProjectID                 string `json:"projectId"`
		SequenceID                string `json:"sequenceId"`
		ExportIntentID            string `json:"exportIntentId"`
		ExpectedRevision          string `json:"expectedRevision"`
		ObservedRevision          string `json:"observedRevision"`
		ExportID                  string `json:"exportId"`
		Format                    string `json:"format"`
		ItemCount                 int    `json:"itemCount"`
		OrderedManifestJSONSHA256 string `json:"orderedManifestJsonSHA256"`
		OrderedManifestCSVSHA256  string `json:"orderedManifestCsvSHA256"`
	}
	if err := json.Unmarshal(metaBytes["export-command.json"], &cmdMarker); err != nil {
		t.Fatalf("parse export-command.json: %v", err)
	}
	if cmdMarker.ProtocolVersion != 1 ||
		cmdMarker.ProjectID != projectID ||
		cmdMarker.SequenceID != "main" ||
		cmdMarker.ExportIntentID != exportIntentID ||
		cmdMarker.ExpectedRevision != revisionAfter ||
		cmdMarker.ObservedRevision != revisionAfter ||
		cmdMarker.ExportID != exportID ||
		cmdMarker.Format != foundation.ExportFormat ||
		cmdMarker.ItemCount != 4 ||
		cmdMarker.OrderedManifestJSONSHA256 != actualJSONSHA ||
		cmdMarker.OrderedManifestCSVSHA256 != actualCSVSHA {
		t.Fatalf("export-command.json mismatch: %+v", cmdMarker)
	}

	// Parse and validate ordered-manifest.json top-level fields and every item against [Shot3, Shot1, Shot4, Shot2].
	var manifest foundation.ExportManifest
	if err := json.Unmarshal(metaBytes["ordered-manifest.json"], &manifest); err != nil {
		t.Fatalf("parse ordered-manifest.json: %v", err)
	}
	if manifest.SchemaVersion != foundation.SchemaVersion ||
		manifest.ProjectID != projectID ||
		manifest.ExportID != exportID ||
		manifest.SequenceID != "main" ||
		len(manifest.Items) != 4 {
		t.Fatalf("ordered-manifest.json header mismatch: %+v", manifest)
	}
	for idx, want := range expectedShots {
		item := manifest.Items[idx]
		wantRel := fmt.Sprintf("exports/commands-v1/%s/media/%03d_%s.mp4", exportID, idx+1, want.selResID)
		if item.ExportID != exportID ||
			item.SequenceIndex != idx+1 ||
			item.SequenceItemID != want.seqID ||
			item.ShotID != want.shotID ||
			item.CandidateID != want.selCandID ||
			item.ResultID != want.selResID ||
			item.RelativePath != wantRel ||
			item.SHA256 != want.selHash ||
			item.ByteLength != int64(len(want.selBytes)) {
			t.Fatalf("manifest item[%d] mismatch: got %+v want rel=%s shot=%s cand=%s seq=%s res=%s", idx, item, wantRel, want.shotID, want.selCandID, want.seqID, want.selResID)
		}
		// Verify corresponding media/00N_<resultId>.mp4 clip exists strictly inside bundleDir/media, is regular,
		// has ISO-BMFF MP4 signature, and matches original bytes bit-for-bit.
		clipPath := filepath.Join(root, projectID, filepath.FromSlash(item.RelativePath))
		if filepath.Dir(clipPath) != mediaDir {
			t.Fatalf("clip path %q escaped bundle media dir %q", clipPath, mediaDir)
		}
		info, err := os.Lstat(clipPath)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("expected regular exported clip at %s, err=%v", clipPath, err)
		}
		clipBytes, err := os.ReadFile(clipPath)
		if err != nil {
			t.Fatalf("read clip %s: %v", clipPath, err)
		}
		if !bytes.Equal(clipBytes, want.selBytes) || http.DetectContentType(clipBytes) != "video/mp4" {
			t.Fatalf("exported clip[%d] bytes or MP4 signature mismatch", idx)
		}
	}

	// Verify ordered-manifest.csv header and all 10 columns across all 4 rows.
	rows, err := csv.NewReader(bytes.NewReader(metaBytes["ordered-manifest.csv"])).ReadAll()
	if err != nil || len(rows) != 5 {
		t.Fatalf("expected 5 CSV rows (header + 4 shots), got len=%d err=%v", len(rows), err)
	}
	wantHeader := []string{"exportId", "sequenceIndex", "sequenceItemId", "shotId", "candidateId", "resultId", "relativePath", "sha256", "byteLength", "duration"}
	if len(rows[0]) != len(wantHeader) {
		t.Fatalf("CSV header column count = %d, want %d (%v)", len(rows[0]), len(wantHeader), rows[0])
	}
	for c, col := range wantHeader {
		if rows[0][c] != col {
			t.Fatalf("CSV header[%d] = %q, want %q", c, rows[0][c], col)
		}
	}
	for idx, want := range expectedShots {
		row := rows[idx+1]
		if len(row) != 10 {
			t.Fatalf("CSV row %d column count = %d, want 10 (%v)", idx+1, len(row), row)
		}
		wantRel := fmt.Sprintf("exports/commands-v1/%s/media/%03d_%s.mp4", exportID, idx+1, want.selResID)
		if row[0] != exportID ||
			row[1] != strconv.Itoa(idx+1) ||
			row[2] != want.seqID ||
			row[3] != want.shotID ||
			row[4] != want.selCandID ||
			row[5] != want.selResID ||
			row[6] != wantRel ||
			row[7] != want.selHash ||
			row[8] != strconv.Itoa(len(want.selBytes)) {
			t.Fatalf("CSV row %d mismatch: got %v", idx+1, row)
		}
	}
}
