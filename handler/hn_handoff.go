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
		FailWithStatus(w, http.StatusInternalServerError, "HN 剪映草稿列表读取失败")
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
		FailWithStatus(w, http.StatusBadRequest, "HN 剪映草稿导出只接受 JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input *service.HNCreateJianyingDraftInput
	if decoder.Decode(&input) != nil || input == nil || decoder.Decode(new(any)) != io.EOF {
		FailWithStatus(w, http.StatusBadRequest, "HN 剪映草稿参数无效或含不支持的字段")
		return
	}
	summary, err := service.CreateHNJianyingDraft(r.Context(), root, projectID, *input)
	switch {
	case err == nil:
		OK(w, summary)
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 剪映草稿参数无效")
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的 HN 项目")
	case errors.Is(err, service.ErrHNHandoffEmptySequence):
		FailWithStatus(w, http.StatusConflict, "主序列为空或存在缺失的已归档视频片段")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 剪映草稿导出失败")
	}
}

func HNRoughCutContent(w http.ResponseWriter, r *http.Request, projectID, handoffID string) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 粗剪预览未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	file, _, mimeType, err := service.OpenHNRoughCutMedia(root, projectID, handoffID)
	switch {
	case err == nil:
	case errors.Is(err, service.ErrHNHandoffInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 项目或草稿标识无效")
		return
	case errors.Is(err, service.ErrHNHandoffNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的粗剪预览视频")
		return
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 粗剪预览视频读取失败")
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, file)
}
