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
		FailWithStatus(w, http.StatusUnauthorized, "AI Studio API Key 未配置或无效（请在启动后端时检查环境变量 HN_GEMINI_API_KEY，或使用网页 JSON 导入）")
	case errors.Is(err, service.ErrHNStoryboardGeoBlocked):
		FailWithStatus(w, http.StatusForbidden, "当前代理节点所在地区不支持 Google AI Studio API（例如香港/澳门节点会被拒绝），请将代理切换至美国、日本或新加坡节点后重试")
	case errors.Is(err, service.ErrHNStoryboardModelNotFound):
		FailWithStatus(w, http.StatusNotFound, "所选 AI Studio 模型已下线或当前账号不可用（404），请切换其他模型（推荐 gemini-3.5-flash-lite）")
	case errors.Is(err, service.ErrHNStoryboardRateLimited):
		FailWithStatus(w, http.StatusTooManyRequests, "AI Studio API 请求触发速率/配额上限，请稍后再试或切换 gemini-3.5-flash-lite / 网页 JSON 导入")
	case errors.Is(err, service.ErrHNStoryboardOverloaded):
		FailWithStatus(w, http.StatusServiceUnavailable, "AI Studio 模型当前繁忙（503），请稍后重试或切换其他模型")
	case errors.Is(err, service.ErrHNStoryboardExecution):
		FailWithStatus(w, http.StatusBadGateway, "自动拆镜执行失败或返回格式无法解析，请查看后端终端日志并检查代理节点后重试")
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
