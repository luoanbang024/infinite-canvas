package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/tigerowo/infinite-canvas/service"
)

var (
	hnProviderMu      sync.RWMutex
	hnProviderFactory = func() service.HNVideoProvider { return service.DefaultHNGoogleProvider() }
)

// setHNVideoProviderFactory is an unexported test seam for handler tests.
func setHNVideoProviderFactory(fn func() service.HNVideoProvider) func() {
	hnProviderMu.Lock()
	prev := hnProviderFactory
	if fn != nil {
		hnProviderFactory = fn
	}
	hnProviderMu.Unlock()
	return func() {
		hnProviderMu.Lock()
		hnProviderFactory = prev
		hnProviderMu.Unlock()
	}
}

func currentHNVideoProvider() service.HNVideoProvider {
	hnProviderMu.RLock()
	fn := hnProviderFactory
	hnProviderMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func hnProviderCommonGate(w http.ResponseWriter, r *http.Request, expectedMethod string, requireEmptyBody bool) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !hnLocalRequest(w, r) {
		return false
	}
	if r.Method != expectedMethod {
		FailWithStatus(w, http.StatusMethodNotAllowed, "HN Provider 接口方法不受支持")
		return false
	}
	if r.Header.Get("X-HN-Local-Request") != "1" {
		FailWithStatus(w, http.StatusForbidden, "HN Provider 接口需要显式本机请求标记")
		return false
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
		FailWithStatus(w, http.StatusForbidden, "HN Provider 接口不接受凭据请求头或查询参数")
		return false
	}
	if requireEmptyBody && r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
		var buf [1]byte
		n, err := r.Body.Read(buf[:])
		if n > 0 || (err != nil && err != io.EOF) {
			FailWithStatus(w, http.StatusBadRequest, "该 HN Provider 接口不接受请求正文")
			return false
		}
	}
	return true
}

func HNProviderOptions(w http.ResponseWriter, r *http.Request, readOnly bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !hnLocalRequest(w, r) {
		return
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
		FailWithStatus(w, http.StatusForbidden, "HN Provider 预检不接受凭据或查询参数")
		return
	}
	allowedMethod := http.MethodPost
	allowedHeaders := map[string]bool{"content-type": true, "x-hn-local-request": true}
	allowHeaderValue := "Content-Type, X-HN-Local-Request"
	if readOnly {
		allowedMethod = http.MethodGet
		allowedHeaders = map[string]bool{"x-hn-local-request": true, "range": true}
		allowHeaderValue = "X-HN-Local-Request, Range"
	}
	if r.Header.Get("Access-Control-Request-Method") != allowedMethod {
		FailWithStatus(w, http.StatusForbidden, "HN Provider 接口只接受预期方法")
		return
	}
	if reqHeaders := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers")); reqHeaders != "" {
		for _, part := range strings.Split(reqHeaders, ",") {
			name := strings.ToLower(strings.TrimSpace(part))
			if name == "" || !allowedHeaders[name] {
				FailWithStatus(w, http.StatusForbidden, "HN Provider 预检包含未授权请求头")
				return
			}
		}
	}
	w.Header().Set("Access-Control-Allow-Methods", allowedMethod)
	w.Header().Set("Access-Control-Allow-Headers", allowHeaderValue)
	w.WriteHeader(http.StatusNoContent)
}

func HNProviderOptionsMethods(w http.ResponseWriter, r *http.Request, methods ...string) {
	w.Header().Set("Cache-Control", "no-store")
	if !hnLocalRequest(w, r) {
		return
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
		FailWithStatus(w, http.StatusForbidden, "HN Provider 预检不接受凭据或查询参数")
		return
	}
	reqMethod := r.Header.Get("Access-Control-Request-Method")
	matched := false
	for _, m := range methods {
		if reqMethod == m {
			matched = true
			break
		}
	}
	if !matched {
		FailWithStatus(w, http.StatusForbidden, "HN Provider 接口只接受预期方法")
		return
	}
	allowedHeaders := map[string]bool{"x-hn-local-request": true}
	allowHeaderValue := "X-HN-Local-Request"
	switch reqMethod {
	case http.MethodPost:
		allowedHeaders["content-type"] = true
		allowHeaderValue = "Content-Type, X-HN-Local-Request"
	case http.MethodGet:
		allowedHeaders["range"] = true
		allowHeaderValue = "X-HN-Local-Request, Range"
	}
	if reqHeaders := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers")); reqHeaders != "" {
		for _, part := range strings.Split(reqHeaders, ",") {
			name := strings.ToLower(strings.TrimSpace(part))
			if name == "" || !allowedHeaders[name] {
				FailWithStatus(w, http.StatusForbidden, "HN Provider 预检包含未授权请求头")
				return
			}
		}
	}
	w.Header().Set("Access-Control-Allow-Methods", strings.Join(methods, ", "))
	w.Header().Set("Access-Control-Allow-Headers", allowHeaderValue)
	w.WriteHeader(http.StatusNoContent)
}

func HNProviderStatus(w http.ResponseWriter, r *http.Request) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	p := currentHNVideoProvider()
	providers := []service.HNVideoProviderStatus{}
	if p != nil {
		providers = append(providers, p.Status())
	}
	OK(w, map[string]any{
		"projectsRootConfigured": strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT")) != "",
		"providers":              providers,
	})
}

func HNGenerationExecution(w http.ResponseWriter, r *http.Request, projectID, generationID string) {
	if !hnProviderCommonGate(w, r, http.MethodGet, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	state, err := service.GetHNGenerationExecutionState(root, projectID, generationID)
	if errors.Is(err, service.ErrHNProviderPreflight) {
		FailWithStatus(w, http.StatusBadRequest, "HN 项目或 Generation 标识无效")
		return
	}
	if errors.Is(err, service.ErrHNProviderNotFound) {
		FailWithStatus(w, http.StatusNotFound, "未找到对应的 HN Generation 记录")
		return
	}
	if err != nil {
		FailWithStatus(w, http.StatusInternalServerError, "HN 执行状态读取失败")
		return
	}
	OK(w, state)
}

type hnSubmitGenerationRequest struct {
	ProviderIdentity string `json:"providerIdentity"`
}

func HNSubmitGeneration(w http.ResponseWriter, r *http.Request, projectID, generationID string) {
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
		FailWithStatus(w, http.StatusBadRequest, "HN 提交生成只接受 JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var req hnSubmitGenerationRequest
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		FailWithStatus(w, http.StatusBadRequest, "HN 提交参数无效或含不支持的字段")
		return
	}
	provider := currentHNVideoProvider()
	if provider == nil || !provider.Status().Configured {
		FailWithStatus(w, http.StatusServiceUnavailable, "后端视频 Provider 尚未完成配置")
		return
	}
	if strings.TrimSpace(req.ProviderIdentity) != "" && req.ProviderIdentity != provider.Identity() {
		FailWithStatus(w, http.StatusBadRequest, "请求的 Provider 标识与后端已配置 Provider 不匹配")
		return
	}

	binding, err := service.SubmitHNProviderGeneration(r.Context(), root, projectID, generationID, provider)
	switch {
	case err == nil:
		OK(w, binding)
	case errors.Is(err, service.ErrHNGoogleUnconfigured):
		FailWithStatus(w, http.StatusServiceUnavailable, "后端视频 Provider 尚未完成配置")
	case errors.Is(err, service.ErrHNGoogleAuthFailed), errors.Is(err, service.ErrHNProviderAuth):
		FailWithStatus(w, http.StatusBadGateway, "后端云端鉴权不可用，未发起远端提交，请检查本机 ADC 配置")
	case errors.Is(err, service.ErrHNProviderNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的冻结 Generation 记录")
	case errors.Is(err, service.ErrHNProviderStateConflict):
		FailWithStatus(w, http.StatusConflict, "当前 Generation 状态不允许重复提交，请新建准备记录")
	case errors.Is(err, service.ErrHNProviderPreflight):
		FailWithStatus(w, http.StatusBadRequest, "HN 提交预检未通过，请确认冻结记录、参数及参考图完整性")
	case errors.Is(err, service.ErrHNSubmissionUnknown):
		FailWithStatus(w, http.StatusBadGateway, "提交结果未确认（SUBMISSION_UNKNOWN），不会自动重试，请人工核对后新建准备记录")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 提交执行失败")
	}
}

func HNPollAndArchiveTask(w http.ResponseWriter, r *http.Request, projectID, taskBindingID string) {
	if !hnProviderCommonGate(w, r, http.MethodPost, true) {
		return
	}
	root := strings.TrimSpace(os.Getenv("HN_PROJECTS_ROOT"))
	if root == "" {
		FailWithStatus(w, http.StatusServiceUnavailable, "HN 未启用：未配置 HN_PROJECTS_ROOT")
		return
	}
	provider := currentHNVideoProvider()
	if provider == nil || !provider.Status().Configured {
		FailWithStatus(w, http.StatusServiceUnavailable, "后端视频 Provider 尚未完成配置")
		return
	}

	outcome, err := service.PollAndArchiveHNProviderTask(r.Context(), root, projectID, taskBindingID, provider)
	switch {
	case err == nil:
		OK(w, outcome)
	case errors.Is(err, service.ErrHNGoogleUnconfigured):
		FailWithStatus(w, http.StatusServiceUnavailable, "后端视频 Provider 尚未完成配置")
	case errors.Is(err, service.ErrHNProviderNotFound):
		FailWithStatus(w, http.StatusNotFound, "未找到对应的任务绑定或远端任务")
	case errors.Is(err, service.ErrHNProviderStateConflict):
		FailWithStatus(w, http.StatusConflict, "任务绑定状态冲突或尚未完成提交绑定")
	case errors.Is(err, service.ErrHNProviderAuth), errors.Is(err, service.ErrHNGoogleAuthFailed):
		FailWithStatus(w, http.StatusBadGateway, "后端云端鉴权失败，请检查本机 ADC 配置")
	case errors.Is(err, service.ErrHNProviderTransient):
		FailWithStatus(w, http.StatusBadGateway, "远端生成服务暂不可用，请稍后再次刷新状态")
	case errors.Is(err, service.ErrHNProviderMedia), errors.Is(err, service.ErrHNProviderProtocol):
		FailWithStatus(w, http.StatusBadGateway, "远端响应协议或视频载荷校验未通过")
	case errors.Is(err, service.ErrHNProviderArchiveFailed):
		FailWithStatus(w, http.StatusInternalServerError, "视频已返回但本地原子归档失败，请检查磁盘后重试刷新")
	case errors.Is(err, service.ErrHNProviderPreflight):
		FailWithStatus(w, http.StatusBadRequest, "HN 轮询参数无效")
	default:
		FailWithStatus(w, http.StatusInternalServerError, "HN 轮询归档执行失败")
	}
}
