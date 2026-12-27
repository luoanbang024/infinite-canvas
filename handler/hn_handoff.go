package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tigerowo/infinite-canvas/service"
)

func HNListHandoffs(w http.ResponseWriter, r *http.Request, projectID string) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	list, err := service.ListHNHandoffs(root, projectID)
	switch {
	case err == nil:
		OK(w, list)
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 项目标识无效")
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的 HN 项目")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 交接包列表读取失败")
	}
}

func HNCreateJianyingDraft(w http.ResponseWriter, r *http.Request, projectID string) {
	if !hnProviderCommonGate(w, r, http.MethodPost, false) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		FailWithStatus(w, http.StatusBadRequest, "HN 精剪与导出只接受 JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input *service.HNCreateJianyingDraftInput
	if decoder.Decode(&input) != nil || input == nil || decoder.Decode(new(any)) != io.EOF {
		FailWithStatus(w, http.StatusBadRequest, "HN 精剪与导出参数无效或含不支持的字段")
		return
	}
	summary, err := service.CreateHNJianyingDraft(r.Context(), root, projectID, *input)
	switch {
	case err == nil:
		OK(w, summary)
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 精剪或导出参数无效（请检查入出点、转场时长、字幕或音量范围）")
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的 HN 项目或所选音频素材")
	case errors.Is(err, service.ErrHNHandoffEmptySequence):
		FailWithStatus(w, http.StatusConflict, "主序列为空或存在缺失的已归档视频片段")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 交接包生成失败")
	}
}

func serveHNHandoffFile(
	w http.ResponseWriter,
	r *http.Request,
	projectID, handoffID string,
	opener func(root, projectID, handoffID string) (*os.File, int64, string, error),
	unavailMsg, notFoundMsg, failMsg string,
) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, unavailMsg)
		return
	}
	file, _, mimeType, err := opener(root, projectID, handoffID)
	switch {
	case err == nil:
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 项目或交接包标识无效")
		return
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, notFoundMsg)
		return
	default:
		FailWithStatus(w, http.StatusInternalServerError, failMsg)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, file)
}

func HNRoughCutContent(w http.ResponseWriter, r *http.Request, projectID, handoffID string) {
	serveHNHandoffFile(
		w, r, projectID, handoffID,
		service.OpenHNRoughCutMedia,
		"HN 成片预览未启用：未配置 HN_PROJECTS_ROOT",
		"未找到对应的粗剪/精剪成片视频",
		"HN 成片视频读取失败",
	)
}

func HNFCPXMLContent(w http.ResponseWriter, r *http.Request, projectID, handoffID string) {
	serveHNHandoffFile(
		w, r, projectID, handoffID,
		service.OpenHNFCPXMLFile,
		"HN FCPXML 导出未启用：未配置 HN_PROJECTS_ROOT",
		"未找到对应的 FCPXML 工程文件",
		"HN FCPXML 工程文件读取失败",
	)
}

func HNSubtitlesContent(w http.ResponseWriter, r *http.Request, projectID, handoffID string) {
	serveHNHandoffFile(
		w, r, projectID, handoffID,
		service.OpenHNSubtitlesFile,
		"HN 字幕导出未启用：未配置 HN_PROJECTS_ROOT",
		"未找到对应的 SRT 字幕文件",
		"HN SRT 字幕文件读取失败",
	)
}

func HNListAudioAssets(w http.ResponseWriter, r *http.Request, projectID string) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	list, err := service.ListHNAudioAssets(root, projectID)
	switch {
	case err == nil:
		OK(w, list)
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 项目标识无效")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 音频素材列表读取失败")
	}
}

func HNUploadAudioAsset(w http.ResponseWriter, r *http.Request, projectID string) {
	if !hnProviderCommonGate(w, r, http.MethodPost, false) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, service.HNAudioAssetMaxBytes+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		FailWithStatus(w, http.StatusBadRequest, "音频上传请求无效或超过 32 MiB 限制")
		return
	}
	defer r.MultipartForm.RemoveAll()

	files := r.MultipartForm.File["file"]
	if len(files) != 1 || len(r.MultipartForm.File) != 1 {
		FailWithStatus(w, http.StatusBadRequest, "每次仅允许上传一个音频文件")
		return
	}
	for key := range r.MultipartForm.Value {
		if key != "label" {
			FailWithStatus(w, http.StatusBadRequest, "包含不支持的表单字段")
			return
		}
	}
	labels := r.MultipartForm.Value["label"]
	label := ""
	if len(labels) > 1 {
		FailWithStatus(w, http.StatusBadRequest, "音频标签参数无效")
		return
	}
	if len(labels) == 1 {
		label = labels[0]
	}

	header := files[0]
	_, disposition, err := mime.ParseMediaType(header.Header.Get("Content-Disposition"))
	filename := disposition["filename"]
	if err != nil || filename == "" || filename == "." || filename == ".." || strings.ContainsAny(filename, "/\\:\x00") || header.Size <= 0 || header.Size > service.HNAudioAssetMaxBytes {
		FailWithStatus(w, http.StatusBadRequest, "音频文件为空、文件名不安全或超过 32 MiB 限制")
		return
	}
	f, err := header.Open()
	if err != nil {
		FailWithStatus(w, http.StatusBadRequest, "无法读取所选本地音频文件")
		return
	}
	defer f.Close()

	summary, err := service.UploadHNAudioAsset(r.Context(), root, projectID, label, filename, f, header.Size)
	switch {
	case err == nil:
		OK(w, summary)
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "仅支持有效的 WAV / MP3 / M4A / AAC 本地音频文件")
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的 HN 项目")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 音频素材保存失败")
	}
}

func HNAudioAssetContent(w http.ResponseWriter, r *http.Request, projectID, audioID string) {
	serveHNHandoffFile(
		w, r, projectID, audioID,
		service.OpenHNAudioAssetMedia,
		"HN 音频预览未启用：未配置 HN_PROJECTS_ROOT",
		"未找到对应的音频素材",
		"HN 音频素材读取失败",
	)
}

func HNDeleteAudioAsset(w http.ResponseWriter, r *http.Request, projectID, audioID string) {
	if !hnProviderCommonGate(w, r, http.MethodDelete, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	err := service.DeleteHNAudioAsset(root, projectID, audioID)
	switch {
	case err == nil:
		OK(w, map[string]any{"deleted": true, "audioId": audioID})
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 项目或音频素材标识无效")
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的音频素材")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 音频素材删除失败")
	}
}
