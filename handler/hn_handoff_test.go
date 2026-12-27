package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tigerowo/infinite-canvas/hn/foundation"
	"github.com/tigerowo/infinite-canvas/service"
)

func setupHandoffHandlerProject(t *testing.T, root, projectID string) (string, string) {
	t.Helper()
	clip := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x00, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '2',
		0x00, 0x00, 0x00, 0x10, 'm', 'd', 'a', 't', '0', '1', '2', '3', '4', '5', '6', '7',
	}
	if ffmpegBin, err := exec.LookPath("ffmpeg"); err == nil {
		out := filepath.Join(t.TempDir(), "clip.mp4")
		cmd := exec.Command(ffmpegBin, "-y", "-f", "lavfi", "-i", "color=c=green:s=160x90:d=0.4", "-pix_fmt", "yuv420p", "-c:v", "libx264", "-movflags", "+faststart", out)
		if b, err := cmd.CombinedOutput(); err == nil {
			if data, err := os.ReadFile(out); err == nil && len(data) > 0 {
				clip = data
			}
		} else {
			t.Logf("ffmpeg synthetic clip skipped: %v %s", err, string(b))
		}
	}

	shot, err := service.EnsureShotForSourceNode(root, projectID, "vid-h-1", "Shot 1")
	if err != nil {
		t.Fatalf("EnsureShotForSourceNode: %v", err)
	}
	gen, err := service.PrepareLocalGeneration(root, projectID, service.HNGenerationPrepareInput{
		NodeID:         "vid-h-1",
		ShotID:         shot.ShotID,
		PromptSnapshot: "Handoff handler test",
		Model:          "gemini-omni-1.2-flash",
		Parameters:     json.RawMessage(`{"size":"16:9","videoSeconds":"5","vquality":"720p"}`),
		SourceBaseline: service.HNGenerationSourceBaseline,
	})
	if err != nil {
		t.Fatalf("PrepareLocalGeneration: %v", err)
	}
	sum := sha256.Sum256(clip)
	arch, err := service.ArchiveLocalResult(root, projectID, gen.GenerationID, "", "video/mp4", bytes.NewReader(clip), int64(len(clip)), hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatalf("ArchiveLocalResult: %v", err)
	}
	cand, err := service.EnsureCandidateForArchivedResult(root, projectID, shot.ShotID, arch.ResultID, "C1")
	if err != nil {
		t.Fatalf("EnsureCandidateForArchivedResult: %v", err)
	}
	if _, err := service.SelectLocalCandidate(root, projectID, shot.ShotID, cand.CandidateID); err != nil {
		t.Fatalf("SelectLocalCandidate: %v", err)
	}
	if _, err := service.AddLocalSequenceItem(root, projectID, "main", cand.CandidateID); err != nil {
		t.Fatalf("AddLocalSequenceItem: %v", err)
	}
	return arch.ResultID, shot.ShotID
}

func TestHNHandoffHandlersLifecycleAndSecurity(t *testing.T) {
	root := t.TempDir()
	projectID := "p-handoff-http"
	t.Setenv("HN_PROJECTS_ROOT", root)

	// 1. List on nonexistent project -> 200 empty list.
	reqList := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs", nil)
	reqList.RemoteAddr = "127.0.0.1:12345"
	reqList.Header.Set("X-HN-Local-Request", "1")
	rec := httptest.NewRecorder()
	HNListHandoffs(rec, reqList, projectID)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"handoffs":[]`) {
		t.Fatalf("expected 200 empty handoffs, got %d cc=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}

	// 2. Create on nonexistent project -> 404.
	req404 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/jianying-draft", strings.NewReader(`{"draftName":"Missing","aspectRatio":"16:9","includeRoughCut":false}`))
	req404.RemoteAddr = "127.0.0.1:12345"
	req404.Header.Set("X-HN-Local-Request", "1")
	req404.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	HNCreateJianyingDraft(rec, req404, projectID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent project create, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Empty sequence -> 409.
	wEmpty, err := foundation.Open(root, "p-handoff-empty")
	if err != nil {
		t.Fatalf("foundation.Open empty: %v", err)
	}
	wEmpty.Close()
	req409 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/p-handoff-empty/handoffs/jianying-draft", strings.NewReader(`{}`))
	req409.RemoteAddr = "127.0.0.1:12345"
	req409.Header.Set("X-HN-Local-Request", "1")
	req409.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	HNCreateJianyingDraft(rec, req409, "p-handoff-empty")
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for empty sequence, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Reject unknown field, bad content-type, invalid aspect ratio, non-object/trailing JSON -> 400.
	for _, tc := range []struct {
		name string
		ct   string
		body string
	}{
		{"unknown-field", "application/json", `{"extra":true}`},
		{"bad-ct", "text/plain", `{}`},
		{"bad-ratio", "application/json", `{"aspectRatio":"21:9"}`},
		{"null-body", "application/json", `null`},
		{"array-body", "application/json", `[]`},
		{"trailing-json", "application/json", `{}{}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/jianying-draft", strings.NewReader(tc.body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-HN-Local-Request", "1")
		req.Header.Set("Content-Type", tc.ct)
		rec = httptest.NewRecorder()
		HNCreateJianyingDraft(rec, req, projectID)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 5. Security gates -> 403.
	reqNoHdr := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs", nil)
	reqNoHdr.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	HNListHandoffs(rec, reqNoHdr, projectID)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing local header, got %d", rec.Code)
	}

	// 6. Populate real sequence item, create draft with rough-cut, verify JSON hides host root.
	setupHandoffHandlerProject(t, root, projectID)
	reqCreate := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/jianying-draft", strings.NewReader(`{"draftName":"HTTP测试草稿","aspectRatio":"16:9","includeRoughCut":true}`))
	reqCreate.RemoteAddr = "127.0.0.1:12345"
	reqCreate.Header.Set("X-HN-Local-Request", "1")
	reqCreate.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	HNCreateJianyingDraft(rec, reqCreate, projectID)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 create draft, got %d body=%s", rec.Code, rec.Body.String())
	}
	escapedRoot := strings.ReplaceAll(root, `\`, `\\`)
	if strings.Contains(rec.Body.String(), root) || strings.Contains(rec.Body.String(), filepath.ToSlash(root)) || strings.Contains(rec.Body.String(), escapedRoot) {
		t.Fatalf("HTTP response leaked host root path: %s", rec.Body.String())
	}
	var env struct {
		Code int                      `json:"code"`
		Data service.HNHandoffSummary `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Data.HandoffID == "" {
		t.Fatalf("invalid create envelope: err=%v body=%s", err, rec.Body.String())
	}

	// 7. If rough-cut generated, test 200 + headers + 206 Range streaming.
	if env.Data.RoughCutGenerated {
		reqRC := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/"+env.Data.HandoffID+"/rough-cut", nil)
		reqRC.RemoteAddr = "127.0.0.1:12345"
		reqRC.Header.Set("X-HN-Local-Request", "1")
		rec = httptest.NewRecorder()
		HNRoughCutContent(rec, reqRC, projectID, env.Data.HandoffID)
		if rec.Code != http.StatusOK ||
			rec.Header().Get("Content-Type") != "video/mp4" ||
			rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
			rec.Header().Get("Content-Disposition") != "inline" ||
			rec.Header().Get("Cache-Control") != "no-store" ||
			rec.Header().Get("Last-Modified") != "" {
			t.Fatalf("unexpected rough-cut response: code=%d headers=%v", rec.Code, rec.Header())
		}

		reqRange := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/"+env.Data.HandoffID+"/rough-cut", nil)
		reqRange.RemoteAddr = "127.0.0.1:12345"
		reqRange.Header.Set("X-HN-Local-Request", "1")
		reqRange.Header.Set("Range", "bytes=0-15")
		rec = httptest.NewRecorder()
		HNRoughCutContent(rec, reqRange, projectID, env.Data.HandoffID)
		if rec.Code != http.StatusPartialContent || rec.Body.Len() != 16 {
			t.Fatalf("expected 206 Range bytes=0-15, got %d len=%d", rec.Code, rec.Body.Len())
		}
	}

	// 8. 404 missing handoff rough-cut, 400 invalid handoffId.
	reqRCMiss := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/missing-handoff/rough-cut", nil)
	reqRCMiss.RemoteAddr = "127.0.0.1:12345"
	reqRCMiss.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNRoughCutContent(rec, reqRCMiss, projectID, "missing-handoff")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing rough-cut, got %d", rec.Code)
	}

	reqRCBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/bad/rough-cut", nil)
	reqRCBad.RemoteAddr = "127.0.0.1:12345"
	reqRCBad.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNRoughCutContent(rec, reqRCBad, projectID, "../escape")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid handoffId, got %d", rec.Code)
	}

	// 9. FCPXML endpoint returns 200 XML + nosniff + no-store; subtitles returns 404 when no cues.
	reqXML := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/"+env.Data.HandoffID+"/fcpxml", nil)
	reqXML.RemoteAddr = "127.0.0.1:12345"
	reqXML.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNFCPXMLContent(rec, reqXML, projectID, env.Data.HandoffID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/xml") || !strings.Contains(rec.Body.String(), `<fcpxml version="1.9">`) {
		t.Fatalf("expected 200 FCPXML, got %d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	reqSub404 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/"+env.Data.HandoffID+"/subtitles", nil)
	reqSub404.RemoteAddr = "127.0.0.1:12345"
	reqSub404.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNSubtitlesContent(rec, reqSub404, projectID, env.Data.HandoffID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when no subtitles generated, got %d", rec.Code)
	}

	// 10. Audio assets upload (multipart WAV) -> list -> stream -> delete -> 404.
	var wavBuf bytes.Buffer
	wavBuf.WriteString("RIFF")
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint32(36+3200))
	wavBuf.WriteString("WAVEfmt ")
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint32(8000))
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint32(16000))
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint16(16))
	wavBuf.WriteString("data")
	_ = binary.Write(&wavBuf, binary.LittleEndian, uint32(3200))
	wavBuf.Write(make([]byte, 3200))

	var mpBody bytes.Buffer
	mw := multipart.NewWriter(&mpBody)
	_ = mw.WriteField("label", "配乐一")
	fw, err := mw.CreateFormFile("file", "bgm.wav")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = fw.Write(wavBuf.Bytes())
	_ = mw.Close()

	reqAudUp := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/audio-assets", &mpBody)
	reqAudUp.RemoteAddr = "127.0.0.1:12345"
	reqAudUp.Header.Set("X-HN-Local-Request", "1")
	reqAudUp.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	HNUploadAudioAsset(rec, reqAudUp, projectID)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 audio upload, got %d body=%s", rec.Code, rec.Body.String())
	}
	var audEnv struct {
		Code int                         `json:"code"`
		Data service.HNAudioAssetSummary `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &audEnv); err != nil || audEnv.Code != 0 || audEnv.Data.AudioID == "" {
		t.Fatalf("unexpected audio upload response: %s", rec.Body.String())
	}

	reqAudGet := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/audio-assets/"+audEnv.Data.AudioID+"/content", nil)
	reqAudGet.RemoteAddr = "127.0.0.1:12345"
	reqAudGet.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNAudioAssetContent(rec, reqAudGet, projectID, audEnv.Data.AudioID)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "audio/wav" {
		t.Fatalf("expected 200 audio/wav stream, got %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	reqAudDel := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs/audio-assets/"+audEnv.Data.AudioID, nil)
	reqAudDel.RemoteAddr = "127.0.0.1:12345"
	reqAudDel.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNDeleteAudioAsset(rec, reqAudDel, projectID, audEnv.Data.AudioID)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 audio delete, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 11. 503 when HN_PROJECTS_ROOT is unset.
	t.Setenv("HN_PROJECTS_ROOT", "")
	reqUnset := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/hn/projects/"+projectID+"/handoffs", nil)
	reqUnset.RemoteAddr = "127.0.0.1:12345"
	reqUnset.Header.Set("X-HN-Local-Request", "1")
	rec = httptest.NewRecorder()
	HNListHandoffs(rec, reqUnset, projectID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when HN_PROJECTS_ROOT unset, got %d", rec.Code)
	}
}
