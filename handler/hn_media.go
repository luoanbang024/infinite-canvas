package handler

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tigerowo/infinite-canvas/service"
)

func serveHNMediaContent(
	w http.ResponseWriter,
	r *http.Request,
	projectID, targetID string,
	opener func(root, projectID, targetID string) (*os.File, int64, time.Time, string, error),
	invalidIDMsg, notFoundMsg, readFailMsg string,
) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 媒体预览未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	file, _, _, mimeType, err := opener(root, projectID, targetID)
	if errors.Is(err, service.ErrHNProviderPreflight) {
		FailWithStatus(w, http.StatusBadRequest, invalidIDMsg)
		return
	}
	if errors.Is(err, service.ErrHNProviderNotFound) {
		FailWithStatus(w, http.StatusNotFound, notFoundMsg)
		return
	}
	if err != nil {
		FailWithStatus(w, http.StatusInternalServerError, readFailMsg)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, file)
}

func HNArchivedResultContent(w http.ResponseWriter, r *http.Request, projectID, resultID string) {
	serveHNMediaContent(
		w,
		r,
		projectID,
		resultID,
		service.OpenHNArchivedResultMedia,
		"HN 项目或结果标识无效",
		"未找到对应的已归档视频结果",
		"HN 视频结果读取失败",
	)
}

func HNReferenceImageContent(w http.ResponseWriter, r *http.Request, projectID, referenceID string) {
	serveHNMediaContent(
		w,
		r,
		projectID,
		referenceID,
		service.OpenHNReferenceImageMedia,
		"HN 项目或参考图标识无效",
		"未找到对应的参考图版本",
		"HN 参考图读取失败",
	)
}
