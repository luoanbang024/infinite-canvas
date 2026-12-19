package handler

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/tigerowo/infinite-canvas/service"
)

func HNWorkbenchSnapshot(w http.ResponseWriter, r *http.Request, projectID string) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 工作台未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	snap, err := service.GetHNWorkbenchSnapshot(root, projectID)
	if errors.Is(err, service.ErrHNProviderPreflight) {
		FailWithStatus(w, http.StatusBadRequest, "HN 项目标识无效")
		return
	}
	if err != nil {
		FailWithStatus(w, http.StatusInternalServerError, "HN 工作台快照读取失败")
		return
	}
	OK(w, snap)
}
