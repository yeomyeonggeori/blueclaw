package httpserver

import (
	"net/http"
	"net/http/pprof"
	"os"

	"github.com/yeomyeonggeori/blueclaw/internal/adminapi"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/userapi"
)

type RouterDependencies struct {
	ServiceTokenPath      string
	PolicyHandler         adminapi.PolicyHandler
	IdentityResolve       adminapi.IdentityResolveHandler
	HealthHandler         HealthHandler
	AuditHandler          *adminapi.AuditHandler
	AttentionHandler      adminapi.AttentionHandler
	TaskMonitorHandler    adminapi.TaskMonitorHandler
	TaskRunHandler        adminapi.TaskRunHandler
	MemoryHandler         adminapi.MemoryHandler
	TaskApprovalHandler   adminapi.TaskApprovalHandler
	HeldCallRedemption    adminapi.HeldCallRedemptionHandler
	AwaitedCall           adminapi.AwaitedCallHandler
	ToolResultForgetting  adminapi.ToolResultForgettingHandler
	HarnessStatusHandler  adminapi.HarnessStatusHandler
	SkillInventoryHandler adminapi.SkillInventoryHandler
	ToolInventoryHandler  adminapi.ToolInventoryHandler
	TaskSearchHandler     adminapi.TaskSearchHandler
	QuiesceHandler        adminapi.QuiesceHandler
	ScheduleHandler       adminapi.ScheduleHandler
	ConnectorDiagnostics  adminapi.ConnectorEventDiagnosticHandler
	LLMCallExchange       adminapi.LLMCallExchangeHandler
	TurnInput             adminapi.TurnInputHandler
	ConversationReset     adminapi.ConversationResetHandler
	BackupHandler         adminapi.BackupHandler
	TaskInboxHandler      userapi.TaskInboxHandler
	TaskActionHandler     userapi.TaskActionHandler
	ConnectorEventHandler *ConnectorEventHandler
	AgentReplyHandler     AgentReplyHandler
	WorkspaceFilesHandler WorkspaceFilesHandler
	PersonaHandler        PersonaHandler
	LearningHandler       adminapi.LearningHandler
	ToolCatalogHandler    http.Handler
	ScriptHostHandler     http.Handler
}

func NewRouter(routerDependencies RouterDependencies) http.Handler {
	multiplexer := http.NewServeMux()

	if routerDependencies.ToolCatalogHandler != nil {
		multiplexer.Handle("/harness/tool-catalog", routerDependencies.ToolCatalogHandler)
		multiplexer.Handle("/harness/tool-catalog/", routerDependencies.ToolCatalogHandler)
	}
	if routerDependencies.ScriptHostHandler != nil {
		multiplexer.Handle(agentruntime.ScriptHostPath+"/", http.StripPrefix(agentruntime.ScriptHostPath, routerDependencies.ScriptHostHandler))
	}
	multiplexer.HandleFunc("GET /admin/api/health", routerDependencies.HealthHandler.HandleHealth)
	multiplexer.HandleFunc("GET /debug/pprof/", pprof.Index)
	multiplexer.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	multiplexer.HandleFunc("GET /admin/api/policy", routerDependencies.PolicyHandler.HandleGetPolicy)
	multiplexer.HandleFunc("POST /admin/api/policy/validate", routerDependencies.PolicyHandler.HandleValidatePolicy)
	multiplexer.HandleFunc("POST /admin/api/policy/save", routerDependencies.PolicyHandler.HandleSavePolicy)
	multiplexer.HandleFunc("POST /admin/api/policy/reload", routerDependencies.PolicyHandler.HandleReloadPolicy)
	multiplexer.HandleFunc("POST /admin/api/people/invite", routerDependencies.PolicyHandler.HandleInvitePerson)
	multiplexer.HandleFunc("DELETE /admin/api/people", routerDependencies.PolicyHandler.HandleRemovePerson)
	multiplexer.HandleFunc("POST /admin/api/people/canonicalize-references", routerDependencies.PolicyHandler.HandleCanonicalizePersonReferences)
	multiplexer.HandleFunc("POST /admin/api/identity/resolve-recipient", routerDependencies.IdentityResolve.HandleResolveRecipient)
	multiplexer.HandleFunc("GET /admin/api/audit", routerDependencies.AuditHandler.HandleListAudit)
	multiplexer.HandleFunc("POST /admin/api/attention/run", routerDependencies.AttentionHandler.HandleRunAttention)
	multiplexer.HandleFunc("GET /admin/api/run", routerDependencies.TaskMonitorHandler.HandleListTaskRun)
	multiplexer.HandleFunc("GET /admin/api/run/search", routerDependencies.TaskSearchHandler.HandleSearchTaskRuns)
	multiplexer.HandleFunc("GET /admin/api/run/detail", routerDependencies.TaskMonitorHandler.HandleGetTaskRun)
	multiplexer.HandleFunc("GET /admin/api/run/llm-call", routerDependencies.LLMCallExchange.HandleGet)
	multiplexer.HandleFunc("GET /admin/api/run/turn-input", routerDependencies.TurnInput.HandleGet)
	multiplexer.HandleFunc("POST /admin/api/run/delete", routerDependencies.TaskMonitorHandler.HandleDeleteTaskRun)
	multiplexer.HandleFunc("POST /admin/api/run/content/request", routerDependencies.TaskMonitorHandler.HandleRequestRunContent)
	multiplexer.HandleFunc("POST /admin/api/run/content/answer", routerDependencies.TaskMonitorHandler.HandleAnswerRunContent)
	multiplexer.HandleFunc("POST /admin/api/run/retry", routerDependencies.TaskMonitorHandler.HandleRetryTaskRun)
	multiplexer.HandleFunc("POST /admin/api/run/start", routerDependencies.TaskRunHandler.HandleRunTask)
	multiplexer.HandleFunc("POST /admin/api/run/cancel", routerDependencies.TaskRunHandler.HandleCancelTaskRun)
	multiplexer.HandleFunc("POST /admin/api/run/approve", routerDependencies.TaskApprovalHandler.HandleApproveTaskRun)
	multiplexer.HandleFunc("POST /admin/api/held-call/redeem", routerDependencies.HeldCallRedemption.HandleRedeemHeldCall)
	multiplexer.HandleFunc("POST /admin/api/held-call/awaiting", routerDependencies.AwaitedCall.HandleFindAwaitedCall)
	multiplexer.HandleFunc("POST /admin/api/tool-results/forget", routerDependencies.ToolResultForgetting.HandleForget)
	multiplexer.HandleFunc("GET /admin/api/harness", routerDependencies.HarnessStatusHandler.HandleGetHarnessStatus)
	multiplexer.HandleFunc("GET /admin/api/skills", routerDependencies.SkillInventoryHandler.HandleListSkills)
	multiplexer.HandleFunc("GET /admin/api/tools", routerDependencies.ToolInventoryHandler.HandleListTools)
	multiplexer.HandleFunc("GET /admin/api/agent-learning/overview", routerDependencies.LearningHandler.HandleOverview)
	multiplexer.HandleFunc("GET /admin/api/agent-learning/skills", routerDependencies.LearningHandler.HandleList)
	multiplexer.HandleFunc("GET /admin/api/agent-learning/skills/{id}", routerDependencies.LearningHandler.HandleGet)
	multiplexer.HandleFunc("POST /admin/api/agent-learning/skills/retire", routerDependencies.LearningHandler.HandleMutation)
	multiplexer.HandleFunc("POST /admin/api/agent-learning/skills/restore", routerDependencies.LearningHandler.HandleMutation)
	multiplexer.HandleFunc("POST /admin/api/agent-learning/skills/protect", routerDependencies.LearningHandler.HandleMutation)
	multiplexer.HandleFunc("GET /admin/api/agent-learning/settings", routerDependencies.LearningHandler.HandleSettings)
	multiplexer.HandleFunc("POST /admin/api/agent-learning/settings", routerDependencies.LearningHandler.HandleSettings)
	multiplexer.HandleFunc("GET /admin/api/agent-learning/soul", routerDependencies.LearningHandler.HandleSoul)
	multiplexer.HandleFunc("GET /admin/api/agent-learning/soul/history", routerDependencies.LearningHandler.HandleSoul)
	multiplexer.HandleFunc("GET /admin/api/quiesce", routerDependencies.QuiesceHandler.HandleGet)
	multiplexer.HandleFunc("POST /admin/api/quiesce", routerDependencies.QuiesceHandler.HandlePost)
	multiplexer.HandleFunc("GET /admin/api/memory/facts", routerDependencies.MemoryHandler.HandleListFacts)
	multiplexer.HandleFunc("POST /admin/api/memory/facts/forget", routerDependencies.MemoryHandler.HandleForgetFacts)
	multiplexer.HandleFunc("GET /admin/api/memory/recall", routerDependencies.MemoryHandler.HandlePreviewRecall)
	multiplexer.HandleFunc("GET /admin/api/schedule", routerDependencies.ScheduleHandler.HandleList)
	multiplexer.HandleFunc("POST /admin/api/schedule/tool-list", routerDependencies.ScheduleHandler.HandleToolList)
	multiplexer.HandleFunc("POST /admin/api/schedule/tool-create", routerDependencies.ScheduleHandler.HandleToolCreate)
	multiplexer.HandleFunc("POST /admin/api/schedule/tool-update", routerDependencies.ScheduleHandler.HandleToolUpdate)
	multiplexer.HandleFunc("POST /admin/api/schedule/tool-cancel", routerDependencies.ScheduleHandler.HandleToolCancel)
	multiplexer.HandleFunc("POST /admin/api/schedule/tool-delete", routerDependencies.ScheduleHandler.HandleToolDelete)
	multiplexer.HandleFunc("POST /admin/api/schedule/cancel", routerDependencies.ScheduleHandler.HandleCancel)
	multiplexer.HandleFunc("POST /admin/api/schedule/delete", routerDependencies.ScheduleHandler.HandleDelete)
	multiplexer.HandleFunc("POST /admin/api/schedule/update", routerDependencies.ScheduleHandler.HandleUpdate)
	multiplexer.HandleFunc("POST /admin/api/schedule/repair-creator", routerDependencies.ScheduleHandler.HandleRepairCreator)
	multiplexer.HandleFunc("GET /admin/api/schedule/summary", routerDependencies.ScheduleHandler.HandleSummary)
	multiplexer.HandleFunc("GET /admin/api/connector/events", routerDependencies.ConnectorDiagnostics.HandleList)
	multiplexer.HandleFunc("POST /admin/api/conversation/reset", routerDependencies.ConversationReset.HandleReset)
	multiplexer.HandleFunc("GET /admin/api/workspace/list", routerDependencies.WorkspaceFilesHandler.HandleList)
	multiplexer.HandleFunc("GET /admin/api/workspace/download", routerDependencies.WorkspaceFilesHandler.HandleDownload)
	multiplexer.HandleFunc("PUT /admin/api/workspace/file", routerDependencies.WorkspaceFilesHandler.HandleUpload)
	multiplexer.HandleFunc("GET /admin/api/persona/user", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleReadUser))
	multiplexer.HandleFunc("GET /admin/api/persona/agent", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleReadAgent))
	multiplexer.HandleFunc("POST /admin/api/persona/agent", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleSeedAgent))
	multiplexer.HandleFunc("PUT /admin/api/persona/agent", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleWriteAgent))
	multiplexer.HandleFunc("POST /admin/api/persona/agent/soul", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleReviseSoul))
	multiplexer.HandleFunc("PUT /admin/api/persona/user", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleWriteUser))
	multiplexer.HandleFunc("POST /admin/api/persona/user", routerDependencies.PersonaHandler.authorized(routerDependencies.PersonaHandler.HandleSeedUser))
	multiplexer.HandleFunc("GET /admin/api/backup/manifest", routerDependencies.BackupHandler.HandleManifest)
	multiplexer.HandleFunc("POST /admin/api/backup/prepare", routerDependencies.BackupHandler.HandlePrepare)
	multiplexer.HandleFunc("POST /admin/api/backup/complete", routerDependencies.BackupHandler.HandleComplete)

	multiplexer.HandleFunc("GET /tasks/api/list", routerDependencies.TaskInboxHandler.HandleListOwnTaskRun)
	multiplexer.HandleFunc("GET /tasks/api/detail", routerDependencies.TaskInboxHandler.HandleGetOwnTaskRun)
	multiplexer.HandleFunc("POST /tasks/api/cancel", routerDependencies.TaskActionHandler.HandleCancelOwnTaskRun)
	multiplexer.HandleFunc("GET /agent/api/replies", routerDependencies.AgentReplyHandler.HandleListReplies)
	if routerDependencies.ConnectorEventHandler != nil {
		multiplexer.HandleFunc("POST /connectors/{platform}/events", routerDependencies.ConnectorEventHandler.HandleConnectorEvent())
	}

	if _, errorValue := os.Stat("web/admin"); errorValue == nil {
		multiplexer.Handle("/_app/", AdminAssetHandler{RootDirectoryPath: "web/admin"})
		multiplexer.Handle("/admin/", http.StripPrefix("/admin/", AdminAssetHandler{RootDirectoryPath: "web/admin"}))
		multiplexer.Handle("/tasks/", TaskInboxHandler{RootDirectoryPath: "web/admin"})
		multiplexer.Handle("/login/", TaskInboxHandler{RootDirectoryPath: "web/admin"})
	}

	return withRecovery(withOriginCheck(withServiceToken(routerDependencies.ServiceTokenPath, multiplexer)))
}
