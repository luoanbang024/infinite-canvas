package router

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tigerowo/infinite-canvas/handler"
	"github.com/tigerowo/infinite-canvas/middleware"
)

func New() *gin.Engine {
	// New local recovery requests never log arbitrary query/header/error text.
	// All existing routes retain Gin's default logger and recovery behavior.
	reorderRequest := func(r *http.Request) bool {
		return strings.HasPrefix(r.URL.Path, "/api/hn/projects/") && (strings.Contains(r.URL.Path, "/reorder-protocol/") || strings.HasSuffix(r.URL.Path, "/reorder-snapshot") || strings.Contains(r.URL.Path, "/reorder-commands"))
	}
	exportRequest := func(r *http.Request) bool {
		return strings.HasPrefix(r.URL.Path, "/api/hn/projects/") && (strings.Contains(r.URL.Path, "/export-protocol/") || strings.Contains(r.URL.Path, "/export-commands"))
	}
	providerRequest := func(r *http.Request) bool {
		return r.URL.Path == "/api/hn/providers/status" ||
			(strings.HasPrefix(r.URL.Path, "/api/hn/projects/") && (strings.HasSuffix(r.URL.Path, "/workbench") || strings.Contains(r.URL.Path, "/storyboard/") || strings.HasSuffix(r.URL.Path, "/handoffs") || strings.Contains(r.URL.Path, "/handoffs/") || strings.HasSuffix(r.URL.Path, "/submit") || strings.HasSuffix(r.URL.Path, "/execution") || strings.HasSuffix(r.URL.Path, "/poll-archive") || (strings.HasSuffix(r.URL.Path, "/content") && (strings.Contains(r.URL.Path, "/results/") || strings.Contains(r.URL.Path, "/references/")))))
	}
	recoveryRequest := func(r *http.Request) bool {
		return providerRequest(r) || exportRequest(r) || reorderRequest(r) || strings.HasPrefix(r.URL.Path, "/api/hn/projects/") && (strings.Contains(r.URL.Path, "/placement-commands") || r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/items"))
	}
	router := gin.New()
	router.Use(gin.LoggerWithConfig(gin.LoggerConfig{Skip: func(c *gin.Context) bool { return recoveryRequest(c.Request) }}), gin.Recovery(), func(c *gin.Context) {
		if recoveryRequest(c.Request) {
			defer func() {
				if recover() != nil {
					msg := "PLACEMENT_STORE_UNAVAILABLE"
					if providerRequest(c.Request) {
						msg = "PROVIDER_OPERATION_UNAVAILABLE"
					} else if exportRequest(c.Request) {
						msg = "EXPORT_STORE_UNAVAILABLE"
					} else if reorderRequest(c.Request) {
						msg = "REORDER_STORE_UNAVAILABLE"
					}
					c.AbortWithStatusJSON(500, gin.H{"code": 1, "data": nil, "msg": msg})
				}
			}()
		}
		c.Next()
	})
	router.RedirectTrailingSlash = false
	_ = router.SetTrustedProxies(nil)
	api := router.Group("/api")
	api.POST("/hn/projects/:projectId/references", func(c *gin.Context) {
		handler.HNFreezeReference(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/references", gin.WrapF(handler.HNReferenceOptions))
	api.POST("/hn/projects/:projectId/shots/ensure", func(c *gin.Context) {
		handler.HNEnsureShot(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/shots/ensure", gin.WrapF(handler.HNReferenceOptions))
	api.POST("/hn/projects/:projectId/generations/prepare", func(c *gin.Context) {
		handler.HNPrepareGeneration(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/generations/prepare", gin.WrapF(handler.HNReferenceOptions))
	api.GET("/hn/providers/status", gin.WrapF(handler.HNProviderStatus))
	api.OPTIONS("/hn/providers/status", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/workbench", func(c *gin.Context) {
		handler.HNWorkbenchSnapshot(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/workbench", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/storyboard/status", func(c *gin.Context) {
		handler.HNStoryboardStatus(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/storyboard/status", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.POST("/hn/projects/:projectId/storyboard/breakdown", func(c *gin.Context) {
		handler.HNStoryboardBreakdown(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/storyboard/breakdown", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, false) })
	api.POST("/hn/projects/:projectId/storyboard/import", func(c *gin.Context) {
		handler.HNStoryboardImport(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/storyboard/import", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, false) })
	api.POST("/hn/projects/:projectId/storyboard/apply", func(c *gin.Context) {
		handler.HNStoryboardApply(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/storyboard/apply", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, false) })
	api.GET("/hn/projects/:projectId/handoffs", func(c *gin.Context) {
		handler.HNListHandoffs(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.POST("/hn/projects/:projectId/handoffs/jianying-draft", func(c *gin.Context) {
		handler.HNCreateJianyingDraft(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/jianying-draft", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, false) })
	api.GET("/hn/projects/:projectId/handoffs/:handoffId/rough-cut", func(c *gin.Context) {
		handler.HNRoughCutContent(c.Writer, c.Request, c.Param("projectId"), c.Param("handoffId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/:handoffId/rough-cut", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/handoffs/:handoffId/fcpxml", func(c *gin.Context) {
		handler.HNFCPXMLContent(c.Writer, c.Request, c.Param("projectId"), c.Param("handoffId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/:handoffId/fcpxml", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/handoffs/:handoffId/subtitles", func(c *gin.Context) {
		handler.HNSubtitlesContent(c.Writer, c.Request, c.Param("projectId"), c.Param("handoffId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/:handoffId/subtitles", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/handoffs/audio-assets", func(c *gin.Context) {
		handler.HNListAudioAssets(c.Writer, c.Request, c.Param("projectId"))
	})
	api.POST("/hn/projects/:projectId/handoffs/audio-assets", func(c *gin.Context) {
		handler.HNUploadAudioAsset(c.Writer, c.Request, c.Param("projectId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/audio-assets", func(c *gin.Context) {
		handler.HNProviderOptionsMethods(c.Writer, c.Request, http.MethodGet, http.MethodPost)
	})
	api.GET("/hn/projects/:projectId/handoffs/audio-assets/:audioId/content", func(c *gin.Context) {
		handler.HNAudioAssetContent(c.Writer, c.Request, c.Param("projectId"), c.Param("audioId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/audio-assets/:audioId/content", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.DELETE("/hn/projects/:projectId/handoffs/audio-assets/:audioId", func(c *gin.Context) {
		handler.HNDeleteAudioAsset(c.Writer, c.Request, c.Param("projectId"), c.Param("audioId"))
	})
	api.OPTIONS("/hn/projects/:projectId/handoffs/audio-assets/:audioId", func(c *gin.Context) {
		handler.HNProviderOptionsMethods(c.Writer, c.Request, http.MethodDelete)
	})
	api.GET("/hn/projects/:projectId/results/:resultId/content", func(c *gin.Context) {
		handler.HNArchivedResultContent(c.Writer, c.Request, c.Param("projectId"), c.Param("resultId"))
	})
	api.OPTIONS("/hn/projects/:projectId/results/:resultId/content", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/references/:referenceId/content", func(c *gin.Context) {
		handler.HNReferenceImageContent(c.Writer, c.Request, c.Param("projectId"), c.Param("referenceId"))
	})
	api.OPTIONS("/hn/projects/:projectId/references/:referenceId/content", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.GET("/hn/projects/:projectId/generations/:generationId/execution", func(c *gin.Context) {
		handler.HNGenerationExecution(c.Writer, c.Request, c.Param("projectId"), c.Param("generationId"))
	})
	api.OPTIONS("/hn/projects/:projectId/generations/:generationId/execution", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, true) })
	api.POST("/hn/projects/:projectId/generations/:generationId/submit", func(c *gin.Context) {
		handler.HNSubmitGeneration(c.Writer, c.Request, c.Param("projectId"), c.Param("generationId"))
	})
	api.OPTIONS("/hn/projects/:projectId/generations/:generationId/submit", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, false) })
	api.POST("/hn/projects/:projectId/task-bindings/:taskBindingId/poll-archive", func(c *gin.Context) {
		handler.HNPollAndArchiveTask(c.Writer, c.Request, c.Param("projectId"), c.Param("taskBindingId"))
	})
	api.OPTIONS("/hn/projects/:projectId/task-bindings/:taskBindingId/poll-archive", func(c *gin.Context) { handler.HNProviderOptions(c.Writer, c.Request, false) })
	api.POST("/hn/projects/:projectId/generations/:generationId/results/local-archive", func(c *gin.Context) {
		handler.HNLocalResultArchive(c.Writer, c.Request, c.Param("projectId"), c.Param("generationId"), "")
	})
	api.POST("/hn/projects/:projectId/archive-jobs/:archiveJobId/retry", func(c *gin.Context) {
		handler.HNLocalResultArchive(c.Writer, c.Request, c.Param("projectId"), "", c.Param("archiveJobId"))
	})
	api.OPTIONS("/hn/projects/:projectId/generations/:generationId/results/local-archive", gin.WrapF(handler.HNReferenceOptions))
	api.OPTIONS("/hn/projects/:projectId/archive-jobs/:archiveJobId/retry", gin.WrapF(handler.HNReferenceOptions))
	api.POST("/hn/projects/:projectId/shots/:shotId/candidates/ensure", func(c *gin.Context) {
		handler.HNEnsureCandidate(c.Writer, c.Request, c.Param("projectId"), c.Param("shotId"))
	})
	api.POST("/hn/projects/:projectId/shots/:shotId/candidates/:candidateId/select", func(c *gin.Context) {
		handler.HNSelectCandidate(c.Writer, c.Request, c.Param("projectId"), c.Param("shotId"), c.Param("candidateId"))
	})
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/items", func(c *gin.Context) {
		handler.HNAddSequenceItem(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.GET("/hn/projects/:projectId/sequences/:sequenceId/items", func(c *gin.Context) {
		handler.HNReadMainSequence(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/placement-commands", func(c *gin.Context) {
		handler.HNPlacementCommand(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.GET("/hn/projects/:projectId/sequences/:sequenceId/placement-commands/:placementIntentId", func(c *gin.Context) {
		handler.HNLookupPlacement(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"), c.Param("placementIntentId"))
	})
	api.OPTIONS("/hn/projects/:projectId/sequences/:sequenceId/placement-commands", gin.WrapF(handler.HNReferenceOptions))
	api.OPTIONS("/hn/projects/:projectId/sequences/:sequenceId/placement-commands/:placementIntentId", gin.WrapF(handler.HNPlacementReadOptions))
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/reorder-protocol/initialize", func(c *gin.Context) {
		handler.HNInitializeReorder(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.GET("/hn/projects/:projectId/sequences/:sequenceId/reorder-snapshot", func(c *gin.Context) {
		handler.HNReorderSnapshot(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/reorder-commands", func(c *gin.Context) {
		handler.HNReorderCommand(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.GET("/hn/projects/:projectId/sequences/:sequenceId/reorder-commands/:reorderIntentId", func(c *gin.Context) {
		handler.HNLookupReorder(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"), c.Param("reorderIntentId"))
	})
	for _, path := range []string{"/hn/projects/:projectId/sequences/:sequenceId/reorder-snapshot", "/hn/projects/:projectId/sequences/:sequenceId/reorder-commands/:reorderIntentId"} {
		api.OPTIONS(path, func(c *gin.Context) { handler.HNReorderOptions(c.Writer, c.Request, true) })
	}
	for _, path := range []string{"/hn/projects/:projectId/sequences/:sequenceId/reorder-protocol/initialize", "/hn/projects/:projectId/sequences/:sequenceId/reorder-commands"} {
		api.OPTIONS(path, func(c *gin.Context) { handler.HNReorderOptions(c.Writer, c.Request, false) })
	}
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/reorder", func(c *gin.Context) {
		handler.HNReorderSequence(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	for _, path := range []string{"/hn/projects/:projectId/shots/:shotId/candidates/ensure", "/hn/projects/:projectId/shots/:shotId/candidates/:candidateId/select", "/hn/projects/:projectId/sequences/:sequenceId/items", "/hn/projects/:projectId/sequences/:sequenceId/reorder"} {
		api.OPTIONS(path, func(c *gin.Context) {
			if c.Request.Header.Get("Access-Control-Request-Method") == http.MethodGet && strings.HasSuffix(c.Request.URL.Path, "/sequences/main/items") {
				handler.HNPlacementReadOptions(c.Writer, c.Request)
				return
			}
			handler.HNReferenceOptions(c.Writer, c.Request)
		})
	}

	api.POST("/hn/projects/:projectId/sequences/:sequenceId/export-protocol/initialize", func(c *gin.Context) {
		handler.HNInitializeExportProtocol(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/export-commands", func(c *gin.Context) {
		handler.HNExportCommand(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.GET("/hn/projects/:projectId/sequences/:sequenceId/export-commands/:exportIntentId", func(c *gin.Context) {
		handler.HNLookupExportCommand(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"), c.Param("exportIntentId"))
	})
	api.GET("/hn/projects/:projectId/sequences/:sequenceId/export-commands/:exportIntentId/bundle-verification", func(c *gin.Context) {
		handler.HNVerifyExportBundle(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"), c.Param("exportIntentId"))
	})
	for _, path := range []string{"/hn/projects/:projectId/sequences/:sequenceId/export-protocol/initialize", "/hn/projects/:projectId/sequences/:sequenceId/export-commands"} {
		api.OPTIONS(path, func(c *gin.Context) { handler.HNExportCommandOptions(c.Writer, c.Request, false) })
	}
	for _, path := range []string{"/hn/projects/:projectId/sequences/:sequenceId/export-commands/:exportIntentId", "/hn/projects/:projectId/sequences/:sequenceId/export-commands/:exportIntentId/bundle-verification"} {
		api.OPTIONS(path, func(c *gin.Context) { handler.HNExportCommandOptions(c.Writer, c.Request, true) })
	}
	api.POST("/hn/projects/:projectId/sequences/:sequenceId/export", func(c *gin.Context) {
		handler.HNExportSequence(c.Writer, c.Request, c.Param("projectId"), c.Param("sequenceId"))
	})
	api.OPTIONS("/hn/projects/:projectId/sequences/:sequenceId/export", gin.WrapF(handler.HNReferenceOptions))
	api.GET("/health", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	api.POST("/auth/register", gin.WrapF(handler.Register))
	api.POST("/auth/login", gin.WrapF(handler.Login))
	api.GET("/auth/linux-do/authorize", gin.WrapF(handler.LinuxDoAuthorize))
	api.GET("/auth/linux-do/callback", gin.WrapF(handler.LinuxDoCallback))
	api.GET("/auth/me", middleware.OptionalAuth, gin.WrapF(handler.CurrentUser))
	api.GET("/settings", gin.WrapF(handler.Settings))
	api.GET("/storage/config", gin.WrapF(handler.StorageConfig))
	api.GET("/files/:id", func(c *gin.Context) {
		handler.FileInfo(c.Writer, c.Request, c.Param("id"))
	})
	api.GET("/files/:id/content", func(c *gin.Context) {
		handler.FileContent(c.Writer, c.Request, c.Param("id"))
	})
	api.POST("/ai/direct-request", gin.WrapF(handler.PrepareDirectAIRequest))
	api.POST("/ai/autodl/workflows", gin.WrapF(handler.AutoDLWorkflows))
	anonymousFiles := api.Group("/anonymous/files", middleware.AnonymousStorage)
	anonymousFiles.POST("/session", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	anonymousFiles.POST("", gin.WrapF(handler.UploadFile))
	anonymousFiles.DELETE("/:id", func(c *gin.Context) {
		handler.DeleteFile(c.Writer, c.Request, c.Param("id"))
	})
	v1 := api.Group("/v1", middleware.UserAuth)
	v1.POST("/images/generations", gin.WrapF(handler.AIImagesGenerations))
	v1.POST("/images/edits", gin.WrapF(handler.AIImagesEdits))
	v1.POST("/responses", gin.WrapF(handler.AIResponses))
	v1.POST("/chat/completions", gin.WrapF(handler.AIChatCompletions))
	v1.POST("/audio/speech", gin.WrapF(handler.AIAudioSpeech))
	v1.GET("/tts/voices", gin.WrapF(handler.AITTSVoices))
	v1.POST("/canvas/tasks/delete", gin.WrapF(handler.DeleteUserCanvasTasks))
	v1.POST("/canvas/image-tasks", gin.WrapF(handler.CreateCanvasImageTask))
	v1.GET("/canvas/image-tasks", gin.WrapF(handler.UserCanvasImageTasks))
	v1.POST("/canvas/image-tasks/status", gin.WrapF(handler.BatchCanvasImageTasks))
	v1.GET("/canvas/image-tasks/:id", func(c *gin.Context) {
		handler.GetCanvasImageTask(c.Writer, c.Request, c.Param("id"))
	})
	v1.DELETE("/canvas/image-tasks/:id", func(c *gin.Context) {
		handler.DeleteUserCanvasImageTask(c.Writer, c.Request, c.Param("id"))
	})
	v1.POST("/canvas/audio-tasks", gin.WrapF(handler.CreateCanvasAudioTask))
	v1.GET("/canvas/audio-tasks/:id", func(c *gin.Context) {
		handler.GetCanvasAudioTask(c.Writer, c.Request, c.Param("id"))
	})
	v1.POST("/ai-logs", gin.WrapF(handler.ClientAICallLog))
	v1.POST("/videos", gin.WrapF(handler.AIVideos))
	v1.GET("/video-tasks", gin.WrapF(handler.UserVideoTasks))
	v1.DELETE("/video-tasks/:id", func(c *gin.Context) {
		handler.DeleteUserVideoTask(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/videos/:id", func(c *gin.Context) {
		handler.AIVideo(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/videos/:id/content", func(c *gin.Context) {
		handler.AIVideoContent(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/workflows", gin.WrapF(handler.UserWorkflows))
	v1.POST("/workflows", gin.WrapF(handler.SaveUserWorkflow))
	v1.POST("/workflows/agent-draft", gin.WrapF(handler.DraftUserWorkflow))
	v1.DELETE("/workflows/:id", func(c *gin.Context) {
		handler.DeleteUserWorkflow(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/agent-skills", gin.WrapF(handler.UserAgentSkills))
	v1.POST("/agent-skills", gin.WrapF(handler.SaveUserAgentSkill))
	v1.DELETE("/agent-skills/:id", func(c *gin.Context) {
		handler.DeleteUserAgentSkill(c.Writer, c.Request, c.Param("id"))
	})
	v1.POST("/storage/measure", gin.WrapF(handler.MeasureUserStorageProvider))
	v1.POST("/files", gin.WrapF(handler.UploadFile))
	v1.POST("/files/direct", gin.WrapF(handler.RegisterDirectFile))
	v1.DELETE("/files/:id", func(c *gin.Context) {
		handler.DeleteFile(c.Writer, c.Request, c.Param("id"))
	})
	v1.DELETE("/files/:id/record", func(c *gin.Context) {
		handler.DeleteDirectFileRecord(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/user-config", gin.WrapF(handler.UserConfig))
	v1.POST("/user-config/model", gin.WrapF(handler.SaveUserModelConfig))
	v1.POST("/workflow-providers/runninghub/inspect", gin.WrapF(handler.RunningHubInspect))
	v1.POST("/workflow-tasks", gin.WrapF(handler.CreateWorkflowTask))
	v1.GET("/workflow-tasks/:id", func(c *gin.Context) { handler.GetWorkflowTask(c.Writer, c.Request, c.Param("id")) })
	v1.GET("/comfy-bridges", gin.WrapF(handler.UserComfyBridges))
	v1.POST("/comfy-bridges", gin.WrapF(handler.UserComfyBridges))
	v1.POST("/comfy-bridges/inspect", gin.WrapF(handler.UserComfyBridgeInspect))
	v1.DELETE("/comfy-bridges/:id", func(c *gin.Context) { handler.UserDeleteComfyBridge(c.Writer, c.Request, c.Param("id")) })
	v1.POST("/user-config/storage", gin.WrapF(handler.SaveUserStorageProvider))
	v1.GET("/canvas/projects", gin.WrapF(handler.UserCanvasProjects))
	v1.POST("/canvas/projects", gin.WrapF(handler.SaveUserCanvasProject))
	v1.POST("/canvas/projects/sync", gin.WrapF(handler.SyncUserCanvasProjects))
	v1.POST("/canvas/projects/delete", gin.WrapF(handler.DeleteUserCanvasProjects))
	v1.GET("/user-data/image-history", gin.WrapF(handler.UserImageHistory))
	v1.POST("/user-data/image-history", gin.WrapF(handler.SaveUserImageHistory))
	v1.GET("/generation-logs/videos", gin.WrapF(handler.UserVideoGenerationLogs))
	v1.POST("/generation-logs/videos", gin.WrapF(handler.SaveUserVideoGenerationLogs))
	v1.POST("/generation-logs/videos/delete", gin.WrapF(handler.DeleteUserVideoGenerationLogs))
	v1.DELETE("/generation-logs/videos/:id", func(c *gin.Context) {
		handler.DeleteUserVideoGenerationLog(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/generation-logs/images", gin.WrapF(handler.UserImageGenerationLogs))
	v1.POST("/generation-logs/images", gin.WrapF(handler.SaveUserImageGenerationLogs))
	v1.POST("/generation-logs/images/delete", gin.WrapF(handler.DeleteUserImageGenerationLogs))
	v1.DELETE("/generation-logs/images/:id", func(c *gin.Context) {
		handler.DeleteUserImageGenerationLog(c.Writer, c.Request, c.Param("id"))
	})
	v1.GET("/user-data/assets", gin.WrapF(handler.UserAssetData))
	v1.POST("/user-data/assets", gin.WrapF(handler.SaveUserAssetData))
	api.GET("/proxy-image", gin.WrapF(handler.ProxyImage))
	api.GET("/prompts", middleware.OptionalAuth, gin.WrapF(handler.Prompts))
	api.GET("/agent-skills", gin.WrapF(handler.AgentSkills))
	api.GET("/agent-skills/:id/file", func(c *gin.Context) {
		handler.AgentSkillFile(c.Writer, c.Request, c.Param("id"))
	})
	api.GET("/assets", middleware.OptionalAuth, gin.WrapF(handler.Assets))
	api.POST("/admin/login", gin.WrapF(handler.AdminLogin))

	admin := api.Group("/admin", middleware.AdminAuth)
	admin.GET("/users", gin.WrapF(handler.AdminUsers))
	admin.POST("/users", gin.WrapF(handler.AdminSaveUser))
	admin.POST("/users/:id/credits", func(c *gin.Context) {
		handler.AdminAdjustUserCredits(c.Writer, c.Request, c.Param("id"))
	})
	admin.DELETE("/users/:id", func(c *gin.Context) {
		handler.AdminDeleteUser(c.Writer, c.Request, c.Param("id"))
	})
	admin.GET("/credit-logs", gin.WrapF(handler.AdminCreditLogs))
	admin.POST("/credit-logs", gin.WrapF(handler.AdminSaveCreditLog))
	admin.DELETE("/credit-logs/:id", func(c *gin.Context) {
		handler.AdminDeleteCreditLog(c.Writer, c.Request, c.Param("id"))
	})
	admin.GET("/ai-logs", gin.WrapF(handler.AdminAICallLogs))
	admin.DELETE("/ai-logs", gin.WrapF(handler.AdminDeleteAICallLogs))
	admin.GET("/settings", gin.WrapF(handler.AdminSettings))
	admin.POST("/settings", gin.WrapF(handler.AdminSaveSettings))
	admin.POST("/settings/channel-models", gin.WrapF(handler.AdminChannelModels))
	admin.POST("/settings/channel-test", gin.WrapF(handler.AdminTestChannelModel))
	admin.POST("/workflow-providers/runninghub/inspect", gin.WrapF(handler.AdminRunningHubInspect))
	admin.GET("/comfy-bridges", gin.WrapF(handler.AdminComfyBridges))
	admin.POST("/comfy-bridges", gin.WrapF(handler.AdminComfyBridges))
	admin.POST("/comfy-bridges/inspect", gin.WrapF(handler.AdminComfyBridgeInspect))
	admin.DELETE("/comfy-bridges/:id", func(c *gin.Context) { handler.AdminDeleteComfyBridge(c.Writer, c.Request, c.Param("id")) })
	bridge := api.Group("/bridge/comfy")
	bridge.POST("/heartbeat", gin.WrapF(handler.BridgeComfyHeartbeat))
	bridge.GET("/poll", gin.WrapF(handler.BridgeComfyPoll))
	bridge.POST("/lease", gin.WrapF(handler.BridgeComfyLease))
	bridge.POST("/result", gin.WrapF(handler.BridgeComfyResult))
	admin.POST("/storage/measure", gin.WrapF(handler.AdminMeasureStorageProvider))
	admin.GET("/prompt-categories", gin.WrapF(handler.AdminPromptCategories))
	admin.POST("/prompt-categories/sync", gin.WrapF(handler.AdminSyncPromptCategories))
	admin.POST("/prompt-categories/sync-all", gin.WrapF(handler.AdminSyncAllPromptCategories))
	admin.GET("/prompts", gin.WrapF(handler.AdminPrompts))
	admin.POST("/prompts", gin.WrapF(handler.AdminSavePrompt))
	admin.POST("/prompts/batch-delete", gin.WrapF(handler.AdminDeletePrompts))
	admin.DELETE("/prompts/:id", func(c *gin.Context) {
		handler.AdminDeletePrompt(c.Writer, c.Request, c.Param("id"))
	})
	admin.GET("/agent-skills", gin.WrapF(handler.AdminAgentSkills))
	admin.GET("/agent-skills/:id/files", func(c *gin.Context) {
		handler.AdminAgentSkillFiles(c.Writer, c.Request, c.Param("id"))
	})
	admin.POST("/agent-skills", gin.WrapF(handler.AdminSaveAgentSkill))
	admin.DELETE("/agent-skills/:id", func(c *gin.Context) {
		handler.AdminDeleteAgentSkill(c.Writer, c.Request, c.Param("id"))
	})
	admin.GET("/assets", gin.WrapF(handler.AdminAssets))
	admin.POST("/assets", gin.WrapF(handler.AdminSaveAsset))
	admin.DELETE("/assets/:id", func(c *gin.Context) {
		handler.AdminDeleteAsset(c.Writer, c.Request, c.Param("id"))
	})

	router.NoRoute(middleware.NotFoundJSON)

	return router
}
