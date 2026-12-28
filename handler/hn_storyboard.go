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
		FailWithStatus(w, http.StatusBadRequest, "剧本内容过短/过长，或镜头数、画幅、渠道、模型无效")
	case errors.Is(err, service.ErrHNStoryboardUnavailable):
		FailWithStatus(w, http.StatusServiceUnavailable, "当前拆镜渠道不可用，请切换 AI Studio API 或使用 Gemini 网页 JSON 导入")
	case errors.Is(err, service.ErrHNStoryboardAuthRequired):
		FailWithStatus(w, http.StatusUnauthorized, "AI Studio API Key 未配置或鉴权失败（请在启动后端时设置环境变量 HN_GEMINI_API_KEY，或使用网页 JSON 导入）")
	case errors.Is(err, service.ErrHNStoryboardRateLimited):
		FailWithStatus(w, http.StatusTooManyRequests, "AI Studio API 请求触发速率/配额上限，请稍后再试或切换 gemini-2.5-flash-lite / 网页 JSON 导入")
	case errors.Is(err, service.ErrHNStoryboardExecution):
		FailWithStatus(w, http.StatusBadGateway, "自动拆镜执行失败或返回格式无法解析，请检查网络代理后重试")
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
