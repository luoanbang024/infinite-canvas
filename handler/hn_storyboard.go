package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"

	"github.com/tigerowo/infinite-canvas/service"
)

func HNStoryboardStatus(w http.ResponseWriter, r *http.Request, projectID string) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	status, err := service.GetHNStoryboardStatus(root, projectID)
	switch {
	case err == nil:
		OK(w, status)
	case errors.Is(err, service.ErrHNStoryboardInput):
		FailWithStatus(w, http.StatusBadRequest, "HN 项目标识无效")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 剧本拆镜状态读取失败")
	}
}

func HNStoryboardBreakdown(w http.ResponseWriter, r *http.Request, projectID string) {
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
		FailWithStatus(w, http.StatusBadRequest, "HN 剧本拆镜只接受 JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input *service.HNStoryboardBreakdownInput
	if decoder.Decode(&input) != nil || input == nil || decoder.Decode(new(any)) != io.EOF {
		FailWithStatus(w, http.StatusBadRequest, "HN 剧本拆镜参数无效或含不支持的字段")
		return
	}
	draft, err := service.BreakdownHNStoryboardWithGeminiCLI(r.Context(), root, projectID, *input)
	switch {
	case err == nil:
		OK(w, draft)
	case errors.Is(err, service.ErrHNStoryboardInput):
		FailWithStatus(w, http.StatusBadRequest, "剧本内容过短/过长，或镜头数、画幅、模型、账号档位无效")
	case errors.Is(err, service.ErrHNStoryboardUnavailable):
		FailWithStatus(w, http.StatusServiceUnavailable, "未检测到本机 Gemini CLI，请先安装或使用网页 JSON 导入")
	case errors.Is(err, service.ErrHNStoryboardAuthRequired):
		FailWithStatus(w, http.StatusUnauthorized, "所选 Gemini CLI 账号尚未完成 Google 登录，请先在终端运行登录脚本")
	case errors.Is(err, service.ErrHNStoryboardExecution):
		FailWithStatus(w, http.StatusBadGateway, "Gemini CLI 拆镜执行失败或返回格式无法解析，请重试或切换模型")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 剧本自动拆镜失败")
	}
}

func HNStoryboardImport(w http.ResponseWriter, r *http.Request, projectID string) {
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
		FailWithStatus(w, http.StatusBadRequest, "HN 剧本导入只接受 JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input *service.HNStoryboardImportInput
	if decoder.Decode(&input) != nil || input == nil || decoder.Decode(new(any)) != io.EOF {
		FailWithStatus(w, http.StatusBadRequest, "HN 剧本导入参数无效或含不支持的字段")
		return
	}
	draft, err := service.ImportHNStoryboardJSON(root, projectID, *input)
	switch {
	case err == nil:
		OK(w, draft)
	case errors.Is(err, service.ErrHNStoryboardInput):
		FailWithStatus(w, http.StatusBadRequest, "分镜 JSON 格式无效或镜头内容超出限制（需包含 1–24 条带 visualPrompt 的镜头）")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 剧本分镜导入失败")
	}
}

func HNStoryboardApply(w http.ResponseWriter, r *http.Request, projectID string) {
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
		FailWithStatus(w, http.StatusBadRequest, "HN 批量建镜只接受 JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input *service.HNStoryboardApplyInput
	if decoder.Decode(&input) != nil || input == nil || decoder.Decode(new(any)) != io.EOF {
		FailWithStatus(w, http.StatusBadRequest, "HN 批量建镜参数无效或含不支持的字段")
		return
	}
	res, err := service.ApplyHNStoryboardToProject(root, projectID, *input)
	switch {
	case err == nil:
		OK(w, res)
	case errors.Is(err, service.ErrHNStoryboardInput):
		FailWithStatus(w, http.StatusBadRequest, "分镜列表无效，请检查镜头标题、画面提示词、时长与字幕")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 批量建镜与本地准备失败")
	}
}
