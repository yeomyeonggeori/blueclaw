package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueclaw/internal/persona"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueclaw/internal/toolcallprogress"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type TaskLaunchSource string

const (
	TaskLaunchSourceConnector TaskLaunchSource = "connector"
	TaskLaunchSourceAdmin     TaskLaunchSource = "admin"
	TaskLaunchSourceScheduled TaskLaunchSource = "scheduled"
)

type TaskLauncher struct {
	harness                       agentcontract.Harness
	launchFailureCompleter        LaunchFailureCompleter
	taskRunService                *taskstate.TaskRunService
	toolCatalogBuilder            *ToolCatalogBuilder
	requesterWorkspaceProvisioner RequesterWorkspaceProvisioner
	requesterEmailResolver        RequesterEmailResolver
	agentIdentityProvider         func() agentcontract.AgentIdentity
	agentPersonaProvider          func() persona.Agent
	companyProvider               func() agentcontract.CompanyContext
	companyLocaleProvider         func() string
	approvalGate                  *approvalgate.Gate
	observeTask                   func(TaskLaunchRequest) func(TaskLaunchResult, error)
	rehearsal                     *Rehearsal
}

func (taskLauncher *TaskLauncher) UseTaskObserver(observer func(TaskLaunchRequest) func(TaskLaunchResult, error)) {
	taskLauncher.observeTask = observer
}

func (taskLauncher *TaskLauncher) UseApprovalGate(approvalGate *approvalgate.Gate) {
	taskLauncher.approvalGate = approvalGate
}

type RequesterWorkspaceProvisioner interface {
	ProvisionRequesterWorkspace(context.Context, policy.PersonAccess, string) error
}

type RequesterEmailResolver interface {
	ResolvePersonPrimaryEmail(personID string) string
}

type TaskLaunchRequest struct {
	Source                     TaskLaunchSource
	SourceReference            string
	RequesterPersonID          string
	RequesterName              string
	RequesterCallingName       string
	RequesterHandle            string
	RequesterEmail             string
	RecordCatalog              CatalogClient
	ExternalCatalogs           []ExternalCatalog
	RequesterPlatformUserID    string
	IsRuntimeRestartResume     bool
	ExistingTaskRunID          string
	IsTaskRunOpenedForThisTurn bool
	OriginReplyTargetID        string
	OriginIsThread             bool
	ProfileName                string
	Platform                   string
	ConversationID             string
	DeliveryConversationID     string
	ConversationType           string
	ConversationChannelID      string
	ConversationChannelName    string
	ReplyTargetID              string
	Prompt                     string
	InputParts                 []agentcontract.AgentPart
	ResponseLanguage           string
	VisibleContext             agentcontract.VisibleContext
	ActiveGoal                 agentcontract.ActiveGoal
	PriorTask                  agentcontract.PriorTaskContext
	ScheduledRun               agentcontract.ScheduledRunContext
	ScheduledApprovedCall      *task.ScheduleApprovedCall
	StandingApproval           *approvalgate.StandingApproval
	SettledCalls               []agentcontract.CarriedOutCall
	TaskLevel                  agentcontract.TaskLevel
	DecidedWork                agentcontract.Work
	PendingInput               agentcontract.PendingInputContext
	SkipSkillSelection         bool
	UseEmptyToolCatalog        bool
	AmbientDuty                inboundengagement.AmbientDutyContext
	PinnedToolNames            []string
	PinnedSkillNames           []string
	HistoryProvider            HistoryProvider
	AttachmentMaterialResolver AttachmentMaterialResolver
	PersonAccess               policy.PersonAccess
	AccessibleConversationIDs  []string
	CheckpointSender           agentcontract.AgentCheckpointSender
	ToolCallObserver           toolcallprogress.Observer
	ArtifactManifest           []agentcontract.ArtifactManifestEntry
	TurnStartedAt              time.Time
	ExecutionStartedAt         time.Time
	StepsBeforeLaunch          []StepBeforeLaunch
	requesterPersona           persona.User
	voice                      string
}

type TaskLaunchResult struct {
	TurnResult            agentcontract.AgentTurnResult
	MemoryFacts           []memory.MemoryFact
	ToolNames             []string
	NormalizedProfileName string
}

type taskLaunchStep[T any] interface {
	Name() string
	Run(context.Context, *taskLaunchExecution) (T, error)
}

type taskLaunchExecution struct {
	Launcher              *TaskLauncher
	Request               TaskLaunchRequest
	NormalizedProfileName string
	TaskEvents            *taskEventSubscription
}

const (
	launchStepStatusError          = "error"
	launchStepStatusResult         = "result"
	contextualMemorySearchToolName = "memory_search"
)

type StepBeforeLaunch struct {
	Name      string
	StartedAt time.Time
	Duration  time.Duration
}

type launchStepRecord struct {
	StepName        string `json:"stepName"`
	Status          string `json:"status"`
	StartedAtUnixMs int64  `json:"startedAtUnixMs"`
	DurationMs      int64  `json:"durationMs"`
	Error           string `json:"error,omitempty"`
	errorValue      error  `json:"-"`
}

type launchMemoryResult struct {
	Facts          []memory.MemoryFact
	IdentityCount  int
	RecalledCount  int
	Mode           string
	DegradedReason string
	Error          string
	RecordCount    int
	RecordFailures []string
}

type LaunchFailureCompleter interface {
	CompleteLaunchFailure(context.Context, agentcontract.AgentTurnRequest, string, string, error) agentcontract.AgentTurnResult
}

func (taskLauncher *TaskLauncher) UseLaunchFailureCompleter(launchFailureCompleter LaunchFailureCompleter) {
	taskLauncher.launchFailureCompleter = launchFailureCompleter
}

func NewTaskLauncher(harness agentcontract.Harness, taskRunService *taskstate.TaskRunService, toolCatalogBuilder *ToolCatalogBuilder) *TaskLauncher {
	if toolCatalogBuilder == nil {
		toolCatalogBuilder = NewToolCatalogBuilder()
	}
	return &TaskLauncher{
		harness:            harness,
		taskRunService:     taskRunService,
		toolCatalogBuilder: toolCatalogBuilder,
	}
}

func (taskLauncher *TaskLauncher) UseRequesterWorkspaceProvisioner(provisioner RequesterWorkspaceProvisioner) {
	taskLauncher.requesterWorkspaceProvisioner = provisioner
}

func (taskLauncher *TaskLauncher) UseRequesterEmailResolver(resolver RequesterEmailResolver) {
	taskLauncher.requesterEmailResolver = resolver
}

func (taskLauncher *TaskLauncher) UseAgentIdentityProvider(agentIdentityProvider func() agentcontract.AgentIdentity) {
	taskLauncher.agentIdentityProvider = agentIdentityProvider
}

func (taskLauncher *TaskLauncher) UseAgentPersonaProvider(agentPersonaProvider func() persona.Agent) {
	taskLauncher.agentPersonaProvider = agentPersonaProvider
}

func (taskLauncher *TaskLauncher) UseCompanyProvider(companyProvider func() agentcontract.CompanyContext) {
	taskLauncher.companyProvider = companyProvider
}

func (taskLauncher *TaskLauncher) UseCompanyLocaleProvider(companyLocaleProvider func() string) {
	taskLauncher.companyLocaleProvider = companyLocaleProvider
}

func (taskLauncher *TaskLauncher) companyLocale() string {
	if taskLauncher.companyLocaleProvider == nil {
		return ""
	}
	return taskLauncher.companyLocaleProvider()
}

func (taskLauncher *TaskLauncher) requesterResponseLanguage(request TaskLaunchRequest) string {
	if responseLanguage := strings.TrimSpace(request.ResponseLanguage); responseLanguage != "" {
		return responseLanguage
	}
	if request.requesterPersona.Language != nil && request.requesterPersona.Language.Default != "" {
		return request.requesterPersona.Language.Default
	}
	return strings.TrimSpace(taskLauncher.companyLocale())
}

func (taskLauncher *TaskLauncher) company() agentcontract.CompanyContext {
	if taskLauncher.companyProvider == nil {
		return agentcontract.CompanyContext{}
	}
	return taskLauncher.companyProvider()
}

func (taskLauncher *TaskLauncher) agentIdentity() agentcontract.AgentIdentity {
	if taskLauncher.agentIdentityProvider == nil {
		return agentcontract.AgentIdentity{}
	}
	return taskLauncher.agentIdentityProvider()
}

func (taskLauncher *TaskLauncher) agentPersona() persona.Agent {
	if taskLauncher.agentPersonaProvider == nil {
		return persona.Agent{}
	}
	return taskLauncher.agentPersonaProvider()
}

func (taskLauncher *TaskLauncher) withPersona(request TaskLaunchRequest) TaskLaunchRequest {
	request.requesterPersona, _ = readRequesterPersona(taskLauncher.toolCatalogBuilder.workspaceActorFactory, requesterPersonAccessForTaskLaunch(request), taskLauncher.toolCatalogBuilder.WorkspaceRootPath())
	request.voice = persona.RenderVoiceInstruction(taskLauncher.agentPersona(), request.requesterPersona)
	request.ResponseLanguage = taskLauncher.requesterResponseLanguage(request)
	return request
}

func (taskLauncher *TaskLauncher) resolveRequesterEmail(request TaskLaunchRequest) string {
	personID := strings.TrimSpace(request.RequesterPersonID)
	if taskLauncher.requesterEmailResolver != nil && personID != "" {
		if resolvedEmail := strings.TrimSpace(taskLauncher.requesterEmailResolver.ResolvePersonPrimaryEmail(personID)); resolvedEmail != "" {
			return resolvedEmail
		}
	}
	return request.RequesterEmail
}

func (taskLauncher *TaskLauncher) Launch(ctx context.Context, request TaskLaunchRequest) (TaskLaunchResult, error) {
	var finishObservation func(TaskLaunchResult, error)
	if taskLauncher.observeTask != nil {
		finishObservation = taskLauncher.observeTask(request)
	}
	if request.TurnStartedAt.IsZero() {
		request.TurnStartedAt = time.Now()
	}
	launchResult, errorValue := taskLauncher.launchTask(ctx, request)
	if finishObservation != nil {
		finishObservation(launchResult, errorValue)
	}
	return launchResult, errorValue
}

func (taskLauncher *TaskLauncher) FailWithoutRunning(ctx context.Context, request TaskLaunchRequest, stepName string, reason error) TaskLaunchResult {
	if request.TurnStartedAt.IsZero() {
		request.TurnStartedAt = time.Now()
	}
	return taskLauncher.completeLaunchFailure(ctx, taskLauncher.withPersona(request), normalizeProfileName(request.ProfileName), nil, stepName, nil, reason)
}

type launchTaskRun struct {
	TaskRunID      string
	IsOpenedByHost bool
}

func (taskLauncher *TaskLauncher) openTaskRunForLaunch(request TaskLaunchRequest) launchTaskRun {
	if existingTaskRunID := strings.TrimSpace(request.ExistingTaskRunID); existingTaskRunID != "" {
		return launchTaskRun{TaskRunID: existingTaskRunID, IsOpenedByHost: request.IsTaskRunOpenedForThisTurn}
	}
	taskRun := taskLauncher.taskRunService.CreateTaskRunWithOrigin(request.RequesterPersonID, taskstate.TaskRunOrigin{
		ConversationID: request.ConversationID,
		ReplyTargetID:  request.OriginReplyTargetID,
		IsThread:       request.OriginIsThread,
	}, request.Prompt)
	return launchTaskRun{TaskRunID: taskRun.TaskRunID, IsOpenedByHost: true}
}

func (taskLauncher *TaskLauncher) closeAbandonedLaunchTaskRun(openedTaskRun launchTaskRun, turnTaskRunID string, requesterPersonID string) {
	if !openedTaskRun.IsOpenedByHost {
		return
	}
	usedTaskRunID := strings.TrimSpace(turnTaskRunID)
	if usedTaskRunID == "" || usedTaskRunID == openedTaskRun.TaskRunID {
		return
	}
	if _, isFound := taskLauncher.taskRunService.FindTaskRun(openedTaskRun.TaskRunID); !isFound {
		return
	}
	taskLauncher.taskRunService.AppendTaskEvent(openedTaskRun.TaskRunID, agentcontract.TaskEventTaskAbandonedByTurn, MarshalBody(map[string]string{
		"turnTaskRunID": usedTaskRunID,
	}))
	taskLauncher.taskRunService.CancelTaskRunWithReason(openedTaskRun.TaskRunID, requesterPersonID, "the turn ran on task run "+usedTaskRunID)
}

func (taskLauncher *TaskLauncher) launchTask(ctx context.Context, request TaskLaunchRequest) (TaskLaunchResult, error) {
	launchRecords := recordsOfStepsBeforeLaunch(request.StepsBeforeLaunch)
	normalizedProfileName := normalizeProfileName(request.ProfileName)
	request = taskLauncher.withPersona(request)
	completeFailedLaunch := func(record launchStepRecord, toolNames []string) TaskLaunchResult {
		return taskLauncher.completeLaunchFailure(ctx, request, normalizedProfileName, toolNames, record.StepName, launchRecords, errorFromStepRecord(record))
	}
	resolvedEmail, record := runLaunchStep(ctx, &taskLaunchExecution{Launcher: taskLauncher, Request: request}, resolveRequesterEmailLaunchStep{})
	launchRecords = append(launchRecords, record)
	request.RequesterEmail = resolvedEmail
	ctx = contextAskedByTheRequester(ctx, request)
	if record.Error != "" {
		return completeFailedLaunch(record, nil), nil
	}
	request.PersonAccess = requesterPersonAccessForTaskLaunch(request)
	beforeTheRunOpens := taskLaunchExecution{Launcher: taskLauncher, Request: request, NormalizedProfileName: normalizedProfileName}
	memoryContext, stopLoadingMemory := context.WithCancel(ctx)
	defer stopLoadingMemory()
	memoryLoading := startLaunchStep(memoryContext, beforeTheRunOpens, loadMemoryLaunchStep{})
	workspaceProvisioning := startLaunchStep(ctx, beforeTheRunOpens, provisionRequesterWorkspaceLaunchStep{})
	artifactManifest, record := runLaunchStep(ctx, &beforeTheRunOpens, conversationArtifactManifestLaunchStep{})
	launchRecords = append(launchRecords, record)
	if record.Error != "" {
		workspaceProvisioning.wait()
		return completeFailedLaunch(record, nil), nil
	}
	request.ArtifactManifest = artifactManifest
	if !request.IsRuntimeRestartResume {
		request.ExecutionStartedAt = time.Now()
	}
	openedTaskRun := taskLauncher.openTaskRunForLaunch(request)
	request.ExistingTaskRunID = openedTaskRun.TaskRunID
	taskLauncher.taskRunService.AppendTaskEvent(request.ExistingTaskRunID, task.TaskEventLaunchOrigin, marshalTaskLaunchOrigin(request, normalizedProfileName))
	if request.StandingApproval != nil {
		approvalgate.GrantStandingApproval(taskLauncher.taskRunService, request.ExistingTaskRunID, *request.StandingApproval)
	}
	request.IsTaskRunOpenedForThisTurn = openedTaskRun.IsOpenedByHost
	taskEvents := subscribeToTaskRun(taskLauncher.taskRunService, request.ToolCallObserver, request.ExistingTaskRunID)
	defer taskEvents.stop()
	request.VisibleContext = taskLauncher.visibleContextWithArtifactManifest(request.VisibleContext, request.ArtifactManifest)
	execution := &taskLaunchExecution{
		Launcher:              taskLauncher,
		Request:               request,
		NormalizedProfileName: normalizedProfileName,
		TaskEvents:            taskEvents,
	}
	toolSetBuilding := startLaunchStep(ctx, *execution, buildToolSetLaunchStep{})
	_, record = workspaceProvisioning.wait()
	launchRecords = append(launchRecords, record)
	if record.Error != "" {
		toolSetBuilding.wait()
		return completeFailedLaunch(record, nil), nil
	}
	toolSet, record := toolSetBuilding.wait()
	launchRecords = append(launchRecords, record)
	if record.Error != "" {
		return completeFailedLaunch(record, nil), nil
	}
	toolNames := toolSet.ListToolNames()
	registryAudit, record := runLaunchStep(ctx, execution, auditToolRegistryLaunchStep{ToolSet: toolSet})
	launchRecords = append(launchRecords, record)
	if record.Error != "" {
		return completeFailedLaunch(record, toolNames), nil
	}
	conversationScope := ConversationScopeForRequest(taskLauncher.toolCatalogBuilder.WorkspaceRootPath(), ToolCatalogRequest{
		RequesterPersonID:       request.RequesterPersonID,
		ConversationID:          request.ConversationID,
		ConversationType:        request.ConversationType,
		ConversationChannelID:   request.ConversationChannelID,
		ConversationChannelName: request.ConversationChannelName,
	})
	memoryResult, record := memoryLoading.wait()
	launchRecords = append(launchRecords, record)
	carriedOutCalls, record := runLaunchStep(ctx, execution, carryOutApprovedCallLaunchStep{ToolSet: toolSet})
	launchRecords = append(launchRecords, record)
	if heldRun, isHeldAgain := taskLauncher.runHeldAgainByItsCall(request.ExistingTaskRunID, carriedOutCalls); isHeldAgain {
		taskLauncher.appendLaunchStepRecords(heldRun.TaskRunID, launchRecords)
		return TaskLaunchResult{TurnResult: agentcontract.AgentTurnResult{TaskRun: heldRun}, ToolNames: toolNames, NormalizedProfileName: normalizedProfileName}, nil
	}
	if request.ExistingTaskRunID != "" {
		taskLauncher.taskRunService.AppendTaskEvent(request.ExistingTaskRunID, agentcontract.TaskEventAgentTaskLaunched, marshalTaskLaunchEvent(request, normalizedProfileName, toolNames, registryAudit, len(memoryResult.Facts)))
		taskLauncher.appendStoreMemoryLaunchEvents(request.ExistingTaskRunID, request, memoryResult)
	}
	turnResult, record := runLaunchStep(ctx, execution, runTurnLaunchStep{
		MemoryFacts:       memoryResult.Facts,
		ToolSet:           toolSet,
		ConversationScope: conversationScope,
		CarriedOutCalls:   carriedOutCalls,
	})
	launchRecords = append(launchRecords, record)
	taskLauncher.closeAbandonedLaunchTaskRun(openedTaskRun, turnResult.TaskRun.TaskRunID, request.RequesterPersonID)
	if heldRun, isLeftHeld := taskLauncher.runLeftHeldByItsClient(ctx, record, request.ExistingTaskRunID); isLeftHeld {
		return TaskLaunchResult{TurnResult: agentcontract.AgentTurnResult{TaskRun: heldRun}, ToolNames: toolNames, NormalizedProfileName: normalizedProfileName}, nil
	}
	if cancelledRun, isCancelled := taskLauncher.runCancelledDuringItsTurn(record, request.ExistingTaskRunID); isCancelled {
		taskLauncher.appendLaunchStepRecords(cancelledRun.TaskRunID, launchRecords)
		return TaskLaunchResult{TurnResult: agentcontract.AgentTurnResult{TaskRun: cancelledRun}, ToolNames: toolNames, NormalizedProfileName: normalizedProfileName}, nil
	}
	if record.Error != "" {
		if taskRunID := strings.TrimSpace(turnResult.TaskRun.TaskRunID); taskRunID != "" {
			request.ExistingTaskRunID = taskRunID
		}
		return completeFailedLaunch(record, toolNames), nil
	}
	launchedToolNames := turnResult.ToolNames
	if len(launchedToolNames) == 0 {
		launchedToolNames = toolNames
	}
	if turnResult.TaskRun.TaskRunID != "" {
		taskLauncher.appendLaunchStepRecords(turnResult.TaskRun.TaskRunID, launchRecords)
		if turnResult.TaskRun.TaskRunID != request.ExistingTaskRunID {
			taskLauncher.taskRunService.AppendTaskEvent(turnResult.TaskRun.TaskRunID, agentcontract.TaskEventAgentTaskLaunched, marshalTaskLaunchEvent(request, normalizedProfileName, launchedToolNames, registryAudit, len(memoryResult.Facts)))
			taskLauncher.appendStoreMemoryLaunchEvents(turnResult.TaskRun.TaskRunID, request, memoryResult)
		}
		taskLauncher.appendAmbientDutyLaunchEvent(turnResult.TaskRun.TaskRunID, request)
		taskLauncher.taskRunService.AppendTaskEvent(turnResult.TaskRun.TaskRunID, agentcontract.TaskEventAgentConversationScope, MarshalBody(conversationScope))
	}
	return TaskLaunchResult{
		TurnResult:            turnResult,
		MemoryFacts:           memoryResult.Facts,
		ToolNames:             launchedToolNames,
		NormalizedProfileName: normalizedProfileName,
	}, nil
}

func (taskLauncher *TaskLauncher) runLeftHeldByItsClient(ctx context.Context, record launchStepRecord, taskRunID string) (agentcontract.TaskRun, bool) {
	if record.Error == "" || ctx.Err() == nil || strings.TrimSpace(taskRunID) == "" {
		return agentcontract.TaskRun{}, false
	}
	taskRun, isFound := taskLauncher.taskRunService.FindTaskRun(taskRunID)
	return taskRun, isFound && taskRun.Status == agentcontract.TaskStatusWaitingApproval
}

func (taskLauncher *TaskLauncher) runHeldAgainByItsCall(taskRunID string, carriedOutCalls []agentcontract.CarriedOutCall) (agentcontract.TaskRun, bool) {
	if len(carriedOutCalls) == 0 {
		return agentcontract.TaskRun{}, false
	}
	failure := carriedOutCalls[len(carriedOutCalls)-1].Result.Failure
	if failure == nil || !failure.RequiresApproval {
		return agentcontract.TaskRun{}, false
	}
	taskRun, isFound := taskLauncher.taskRunService.FindTaskRun(taskRunID)
	return taskRun, isFound && taskRun.Status == agentcontract.TaskStatusWaitingApproval
}

func (taskLauncher *TaskLauncher) runCancelledDuringItsTurn(record launchStepRecord, taskRunID string) (agentcontract.TaskRun, bool) {
	if record.Error == "" || strings.TrimSpace(taskRunID) == "" {
		return agentcontract.TaskRun{}, false
	}
	taskRun, isFound := taskLauncher.taskRunService.FindTaskRun(taskRunID)
	return taskRun, isFound && taskRun.Status == agentcontract.TaskStatusCancelled
}

type provisionRequesterWorkspaceLaunchStep struct{}

type resolveRequesterEmailLaunchStep struct{}

func (resolveRequesterEmailLaunchStep) Name() string {
	return "resolve_requester_email"
}

func (resolveRequesterEmailLaunchStep) Run(_ context.Context, execution *taskLaunchExecution) (string, error) {
	return execution.Launcher.resolveRequesterEmail(execution.Request), nil
}

type conversationArtifactManifestLaunchStep struct{}

func (conversationArtifactManifestLaunchStep) Name() string {
	return "conversation_artifact_manifest"
}

func (conversationArtifactManifestLaunchStep) Run(_ context.Context, execution *taskLaunchExecution) ([]agentcontract.ArtifactManifestEntry, error) {
	return execution.Launcher.conversationArtifactManifest(execution.Request, execution.NormalizedProfileName), nil
}

func (provisionRequesterWorkspaceLaunchStep) Name() string {
	return "provision_requester_workspace"
}

func (provisionRequesterWorkspaceLaunchStep) Run(ctx context.Context, execution *taskLaunchExecution) (struct{}, error) {
	provisioner := execution.Launcher.requesterWorkspaceProvisioner
	if provisioner == nil {
		return struct{}{}, nil
	}
	return struct{}{}, provisioner.ProvisionRequesterWorkspace(ctx, execution.Request.PersonAccess, execution.Launcher.toolCatalogBuilder.WorkspaceRootPath())
}

type buildToolSetLaunchStep struct{}

func (buildToolSetLaunchStep) Name() string {
	return "build_tool_set"
}

func (buildToolSetLaunchStep) Run(_ context.Context, execution *taskLaunchExecution) (*toolcontract.ToolSet, error) {
	if execution.Request.UseEmptyToolCatalog {
		return toolcontract.NewToolSet(nil), nil
	}
	return execution.Launcher.toolCatalogBuilder.BuildToolSet(
		execution.Launcher.toolCatalogRequestForLaunch(execution.Request, execution.NormalizedProfileName),
	), nil
}

type auditToolRegistryLaunchStep struct {
	ToolSet *toolcontract.ToolSet
}

func (auditToolRegistryLaunchStep) Name() string {
	return "audit_tool_registry"
}

func (step auditToolRegistryLaunchStep) Run(ctx context.Context, execution *taskLaunchExecution) (ToolRegistryAudit, error) {
	return execution.Launcher.toolCatalogBuilder.BuildToolRegistryAudit(ctx, step.ToolSet)
}

type loadMemoryLaunchStep struct{}

func (loadMemoryLaunchStep) Name() string {
	return "load_memory"
}

func (loadMemoryLaunchStep) Run(ctx context.Context, execution *taskLaunchExecution) (launchMemoryResult, error) {
	recallContext, cancelRecall := context.WithTimeout(ctx, launchGraphMemorySearchTimeout)
	defer cancelRecall()
	recordRecalled := make(chan recordRecall, 1)
	go func() {
		recordRecalled <- recallLaunchRecord(recallContext, execution)
	}()
	memoryResult := recallLaunchMemory(recallContext, execution)
	return memoryResult.withRecord(<-recordRecalled), nil
}

const launchGraphMemorySearchTimeout = 8 * time.Second

func recallLaunchRecord(ctx context.Context, execution *taskLaunchExecution) recordRecall {
	request := execution.Request
	return execution.Launcher.toolCatalogBuilder.recallFromTheRecord(ctx, ToolCatalogRequest{
		RecordCatalog:  request.RecordCatalog,
		RequesterEmail: request.RequesterEmail,
		PersonAccess:   request.PersonAccess,
	}, request.Prompt, recallReachAtLaunch)
}

func (memoryResult launchMemoryResult) withRecord(recall recordRecall) launchMemoryResult {
	memoryResult.Facts = append(memoryResult.Facts, recall.Facts...)
	memoryResult.RecordCount = len(recall.Facts)
	memoryResult.RecordFailures = recall.Failures
	return memoryResult
}

func recallLaunchMemory(ctx context.Context, execution *taskLaunchExecution) launchMemoryResult {
	request := execution.Request
	builder := execution.Launcher.toolCatalogBuilder
	if builder.memoryStores == nil {
		return launchMemoryResult{}
	}
	recalled, errorValue := builder.memoryStores.RecallAcross(
		ctx,
		request.PersonAccess,
		builder.memoryScopes(request.PersonAccess),
		request.Prompt,
		memory.DefaultRecallLimit,
	)
	if errorValue != nil {
		return launchMemoryResult{Error: errorValue.Error()}
	}
	return launchMemoryResult{
		Facts:          recalled.Facts,
		IdentityCount:  memory.IdentityFactCount(recalled.Facts),
		RecalledCount:  len(recalled.Facts),
		Mode:           recalled.Mode,
		DegradedReason: recalled.DegradedReason,
	}
}

func (taskLauncher *TaskLauncher) appendStoreMemoryLaunchEvents(taskRunID string, request TaskLaunchRequest, memoryResult launchMemoryResult) {
	if taskLauncher.toolCatalogBuilder.memoryStores == nil {
		return
	}
	if memoryResult.Error != "" {
		taskLauncher.taskRunService.AppendTaskEvent(taskRunID, "memory.recall_failed", memoryResult.Error)
	} else {
		taskLauncher.taskRunService.AppendTaskEvent(taskRunID, "memory.recall_injected", MarshalBody(map[string]any{
			"identityCount":  memoryResult.IdentityCount,
			"recalledCount":  memoryResult.RecalledCount,
			"characters":     memoryFactCharacterCount(memoryResult.Facts),
			"mode":           memoryResult.Mode,
			"degradedReason": memoryResult.DegradedReason,
			"recordCount":    memoryResult.RecordCount,
		}))
	}
	if len(memoryResult.RecordFailures) > 0 {
		taskLauncher.taskRunService.AppendTaskEvent(taskRunID, "memory.record_recall_failed", strings.Join(memoryResult.RecordFailures, "; "))
	}
	taskLauncher.taskRunService.AppendTaskEvent(taskRunID, "memory.extraction_context", MarshalBody(memory.ExtractionContext{
		RequesterName:  request.RequesterName,
		RequesterEmail: request.RequesterEmail,
		Platform:       request.Platform,
	}))
}

func memoryFactCharacterCount(facts []memory.MemoryFact) int {
	count := 0
	for _, fact := range facts {
		count += len([]rune(fact.Content))
	}
	return count
}

type runTurnLaunchStep struct {
	MemoryFacts       []memory.MemoryFact
	ToolSet           *toolcontract.ToolSet
	ConversationScope ConversationResourceScope
	CarriedOutCalls   []agentcontract.CarriedOutCall
}

func (runTurnLaunchStep) Name() string {
	return "run_turn"
}

func (step runTurnLaunchStep) Run(ctx context.Context, execution *taskLaunchExecution) (agentcontract.AgentTurnResult, error) {
	turnRequest := execution.Launcher.agentTurnRequestForLaunch(
		execution.Request,
		execution.NormalizedProfileName,
		step.MemoryFacts,
		step.ToolSet,
		step.ConversationScope,
		execution.Launcher.skillsForLaunch(execution.Request, execution.NormalizedProfileName),
	)
	turnRequest.CarriedOutCalls = step.CarriedOutCalls
	turnRequest.TaskRunChosen = execution.TaskEvents.follow
	turnContext, endTurn := execution.Launcher.startTurnOnTaskRun(ctx, turnRequest)
	defer endTurn()
	turnResult, errorValue := execution.Launcher.harness.RunTurn(toolcallprogress.WithObserver(turnContext, execution.Request.ToolCallObserver), turnRequest)
	if errorValue == nil {
		turnResult = execution.Launcher.settledTurnResult(turnRequest, turnResult)
	}
	execution.Launcher.recordTurnInput(turnResult.TaskRun.TaskRunID, turnRequest)
	return execution.Launcher.withOverheardRunQuietWhenNothingChanged(execution.Request, step.ToolSet, turnResult), errorValue
}

func recordsOfStepsBeforeLaunch(steps []StepBeforeLaunch) []launchStepRecord {
	records := make([]launchStepRecord, 0, len(steps))
	for _, step := range steps {
		records = append(records, launchStepRecord{
			StepName:        step.Name,
			Status:          launchStepStatusResult,
			StartedAtUnixMs: step.StartedAt.UnixMilli(),
			DurationMs:      step.Duration.Milliseconds(),
		})
	}
	return records
}

func runLaunchStep[T any](ctx context.Context, execution *taskLaunchExecution, step taskLaunchStep[T]) (T, launchStepRecord) {
	startedAt := time.Now()
	result, errorValue := runLaunchStepRecoveringFromPanic(ctx, execution, step)
	record := launchStepRecord{
		StepName:        step.Name(),
		StartedAtUnixMs: startedAt.UnixMilli(),
		DurationMs:      time.Since(startedAt).Milliseconds(),
	}
	if errorValue != nil {
		record.Status = launchStepStatusError
		record.Error = errorValue.Error()
		record.errorValue = errorValue
		return result, record
	}
	record.Status = launchStepStatusResult
	return result, record
}

type launchStepUnderway[T any] struct {
	done   chan struct{}
	result T
	record launchStepRecord
}

func startLaunchStep[T any](ctx context.Context, execution taskLaunchExecution, step taskLaunchStep[T]) *launchStepUnderway[T] {
	underway := &launchStepUnderway[T]{done: make(chan struct{})}
	go func() {
		defer close(underway.done)
		underway.result, underway.record = runLaunchStep(ctx, &execution, step)
	}()
	return underway
}

func (underway *launchStepUnderway[T]) wait() (T, launchStepRecord) {
	<-underway.done
	return underway.result, underway.record
}

func runLaunchStepRecoveringFromPanic[T any](ctx context.Context, execution *taskLaunchExecution, step taskLaunchStep[T]) (result T, errorValue error) {
	defer func() {
		panicValue := recover()
		if panicValue == nil {
			return
		}
		errorValue = fmt.Errorf("%s panicked: %v", step.Name(), panicValue)
	}()
	return step.Run(ctx, execution)
}

func errorFromStepRecord(record launchStepRecord) error {
	if record.errorValue != nil {
		return record.errorValue
	}
	return errors.New(record.Error)
}

func (taskLauncher *TaskLauncher) completeLaunchFailure(ctx context.Context, request TaskLaunchRequest, profileName string, toolNames []string, stepName string, records []launchStepRecord, errorValue error) TaskLaunchResult {
	turnRequest := taskLauncher.agentTurnRequestForLaunch(request, profileName, nil, nil, ConversationResourceScope{}, nil)
	turnResult := taskLauncher.launchFailureCompleter.CompleteLaunchFailure(ctx, turnRequest, "launch", stepName, errorValue)
	turnResult.ToolNames = append([]string{}, toolNames...)
	taskLauncher.appendLaunchStepRecords(turnResult.TaskRun.TaskRunID, records)
	taskLauncher.appendAmbientDutyLaunchEvent(turnResult.TaskRun.TaskRunID, request)
	return TaskLaunchResult{
		TurnResult:            turnResult,
		ToolNames:             append([]string{}, toolNames...),
		NormalizedProfileName: profileName,
	}
}

func (taskLauncher *TaskLauncher) agentTurnRequestForLaunch(request TaskLaunchRequest, profileName string, memoryFacts []memory.MemoryFact, toolSet *toolcontract.ToolSet, conversationScope ConversationResourceScope, availableSkills []agentcontract.SkillInstruction) agentcontract.AgentTurnRequest {
	pinnedToolNames := append([]string{}, request.PinnedToolNames...)
	if toolSet != nil && toolSet.IsAllowed(contextualMemorySearchToolName) {
		pinnedToolNames = appendUniqueString(pinnedToolNames, contextualMemorySearchToolName)
	}
	turnRequest := agentcontract.AgentTurnRequest{
		ArtifactManifest:   request.ArtifactManifest,
		TurnStartedAt:      request.TurnStartedAt,
		ExecutionStartedAt: request.ExecutionStartedAt,
		EnvironmentNow:     request.TurnStartedAt,
		Company:            taskLauncher.company(),
		RequesterIdentity: agentcontract.RequesterIdentity{
			RequesterPersonID:       request.RequesterPersonID,
			RequesterEmail:          request.RequesterEmail,
			RequesterName:           request.RequesterName,
			RequesterPlatformUserID: request.RequesterPlatformUserID,
			RequesterCallingName:    request.RequesterCallingName,
			RequesterHandle:         request.RequesterHandle,
			RequesterCircles:        append([]string{}, request.PersonAccess.Circles...),
		},
		SourceReference:            request.SourceReference,
		IsRuntimeRestartResume:     request.IsRuntimeRestartResume,
		ExistingTaskRunID:          request.ExistingTaskRunID,
		IsTaskRunOpenedForThisTurn: request.IsTaskRunOpenedForThisTurn,
		OriginReplyTargetID:        request.OriginReplyTargetID,
		OriginIsThread:             request.OriginIsThread,
		Platform:                   request.Platform,
		ProfileName:                profileName,
		ConversationID:             request.ConversationID,
		ConversationType:           request.ConversationType,
		Prompt:                     request.Prompt,
		InputParts:                 append([]agentcontract.AgentPart{}, request.InputParts...),
		ResponseLanguage:           request.ResponseLanguage,
		VisibleContext:             request.VisibleContext,
		ActiveGoal:                 request.ActiveGoal,
		PriorTask:                  request.PriorTask,
		ScheduledRun:               request.ScheduledRun,
		TaskLevel:                  request.TaskLevel,
		DecidedWork:                request.DecidedWork,
		PendingInput:               request.PendingInput,
		SkipSkillSelection:         request.SkipSkillSelection,
		MemoryFacts:                contractMemoryFacts(memoryFacts),
		ToolSet:                    toolSet,
		PinnedToolNames:            pinnedToolNames,
		PinnedSkillNames:           append([]string{}, request.PinnedSkillNames...),
		WorkspaceRootPath:          taskLauncher.toolCatalogBuilder.WorkspaceRootPath(),
		WorkspaceDefaultPath:       conversationScope.DefaultDirectoryPath,
		WorkspaceGuidance:          workspaceGuidance(taskLauncher.toolCatalogBuilder.WorkspaceRootPath()),
		AgentIdentity:              taskLauncher.agentIdentity(),
		Voice:                      request.voice,
		CheckpointSender:           request.CheckpointSender,
		AvailableSkills:            availableSkills,
	}
	turnRequest.HostInstruction = hostInstructionForRequest(turnRequest, taskLauncher.rehearsal != nil)
	if requesterPersona := persona.RenderUserInstruction(request.requesterPersona); requesterPersona != "" {
		turnRequest.HostInstruction += "\n\n" + requesterPersona
	}
	return turnRequest
}

func appendUniqueString(values []string, value string) []string {
	for _, existingValue := range values {
		if existingValue == value {
			return values
		}
	}
	return append(values, value)
}

func conversationArtifactStore(taskArtifactService *task.TaskArtifactService) taskstate.TaskArtifactStore {
	if taskArtifactService == nil {
		return nil
	}
	return taskArtifactService
}

func (taskLauncher *TaskLauncher) conversationArtifactManifest(request TaskLaunchRequest, profileName string) []agentcontract.ArtifactManifestEntry {
	if taskLauncher.toolCatalogBuilder.taskRunService == nil {
		return nil
	}
	conversationScope := ConversationScopeForRequest(taskLauncher.toolCatalogBuilder.WorkspaceRootPath(), taskLauncher.toolCatalogRequestForLaunch(request, profileName))
	return buildConversationArtifactManifest(agentcontract.AgentTurnRequest{
		ConversationID:       request.ConversationID,
		ExistingTaskRunID:    request.ExistingTaskRunID,
		WorkspaceRootPath:    taskLauncher.toolCatalogBuilder.WorkspaceRootPath(),
		WorkspaceDefaultPath: conversationScope.DefaultDirectoryPath,
	}, taskLauncher.toolCatalogBuilder.taskRunService, conversationArtifactStore(taskLauncher.toolCatalogBuilder.taskArtifactService), &taskLauncher.toolCatalogBuilder.caches.endedRunArtifacts)
}

func (taskLauncher *TaskLauncher) visibleContextWithArtifactManifest(visibleContext agentcontract.VisibleContext, manifest []agentcontract.ArtifactManifestEntry) agentcontract.VisibleContext {
	for _, artifact := range manifest {
		visibleContext.Materials = append(visibleContext.Materials, agentcontract.VisibleContextMaterial{
			Filename:    filepath.Base(artifact.RelativePath),
			Path:        filepath.ToSlash(filepath.Join(taskLauncher.toolCatalogBuilder.WorkspaceRootPath(), artifact.RelativePath)),
			IsAvailable: true,
		})
	}
	return visibleContext
}

func (taskLauncher *TaskLauncher) appendAmbientDutyLaunchEvent(taskRunID string, request TaskLaunchRequest) {
	ambientDuty := request.AmbientDuty.Normalized()
	if !ambientDuty.IsMatch {
		return
	}
	taskLauncher.taskRunService.AppendTaskEvent(taskRunID, task.TaskEventAmbientDutyLaunch, MarshalBody(map[string]any{
		"dutyName":   ambientDuty.Name,
		"confidence": ambientDuty.Confidence,
	}))
}

func (taskLauncher *TaskLauncher) appendLaunchStepRecords(taskRunID string, records []launchStepRecord) {
	for _, record := range records {
		taskLauncher.taskRunService.AppendTaskEvent(taskRunID, launchStepTaskEventName(record.Status), MarshalBody(record))
	}
}

func launchStepTaskEventName(status string) string {
	if status == launchStepStatusError {
		return agentcontract.TaskEventAgentLaunchStepError
	}
	return agentcontract.TaskEventAgentLaunchStepResult
}

func (taskLauncher *TaskLauncher) toolCatalogRequestForLaunch(request TaskLaunchRequest, profileName string) ToolCatalogRequest {
	return ToolCatalogRequest{
		ProfileName:      profileName,
		Prompt:           request.Prompt,
		RecordCatalog:    request.RecordCatalog,
		ExternalCatalogs: request.ExternalCatalogs,
		Rehearsal:        taskLauncher.rehearsal,
		ToolCallGate: taskLauncher.toolCallGateFor(approvalgate.TurnContext{
			RequesterPersonID: request.RequesterPersonID,
			RequesterEmail:    request.RequesterEmail,
			ResponseLanguage:  request.ResponseLanguage,
			RequesterTimeZone: request.VisibleContext.RequesterTimeZone,
			Voice:             request.voice,
			Prompt:            request.Prompt,
			Platform:          request.Platform,
			ConversationID:    request.ConversationID,
			ConversationType:  request.ConversationType,
			ChannelID:         request.ConversationChannelID,
			ReplyTargetID:     request.ReplyTargetID,
			ExternalProviders: externalCatalogProviderIDs(request.ExternalCatalogs),
		}),
		VisibleContext:             request.VisibleContext,
		RequesterPersonID:          request.RequesterPersonID,
		RequesterName:              request.RequesterName,
		RequesterEmail:             request.RequesterEmail,
		ResponseLanguage:           request.ResponseLanguage,
		RequesterPlatformUserID:    request.RequesterPlatformUserID,
		RunsUnattended:             request.Source == TaskLaunchSourceScheduled,
		ConversationID:             request.ConversationID,
		DeliveryConversationID:     request.DeliveryConversationID,
		ConversationType:           request.ConversationType,
		ConversationChannelID:      request.ConversationChannelID,
		ConversationChannelName:    request.ConversationChannelName,
		ReplyTargetID:              request.ReplyTargetID,
		Platform:                   request.Platform,
		HistoryCursor:              request.VisibleContext.HistoryCursor,
		HistoryProvider:            request.HistoryProvider,
		AttachmentMaterialResolver: request.AttachmentMaterialResolver,
		PersonAccess:               request.PersonAccess,
		AccessibleConversationIDs:  request.AccessibleConversationIDs,
		InputParts:                 append([]agentcontract.AgentPart{}, request.InputParts...),
		ScheduledRun:               request.ScheduledRun,
		RegisteredToolNameCeiling:  registeredToolNameCeilingForLaunch(request),
	}
}

func registeredToolNameCeilingForLaunch(request TaskLaunchRequest) []string {
	if request.Source == TaskLaunchSourceScheduled && task.IsBriefing(task.Schedule{ScheduleID: request.ScheduledRun.ScheduleID, CreatorPersonID: request.RequesterPersonID}) {
		return []string{"task_list", "event_list", "conversation_history", "memory_search", "persona_profile_get"}
	}
	duty, isKnownDuty := inboundengagement.StandingDutyByName(request.AmbientDuty.Name)
	if !request.AmbientDuty.IsMatch || !isKnownDuty {
		return nil
	}
	return duty.ToolNames
}

func requesterPersonAccessForTaskLaunch(request TaskLaunchRequest) policy.PersonAccess {
	return requesterPersonAccess(request.RequesterPersonID, request.PersonAccess)
}

func requesterPersonAccess(requesterPersonID string, personAccess policy.PersonAccess) policy.PersonAccess {
	if strings.TrimSpace(personAccess.PersonID) == "" {
		personAccess.PersonID = strings.TrimSpace(requesterPersonID)
	}
	return policy.EnsureRequesterDefaults(personAccess)
}

func contractMemoryFacts(facts []memory.MemoryFact) []agentcontract.MemoryFact {
	converted := make([]agentcontract.MemoryFact, 0, len(facts))
	for _, fact := range facts {
		converted = append(converted, agentcontract.MemoryFact{
			FactID:          fact.FactID,
			ScopeType:       fact.ScopeType,
			Content:         fact.Content,
			Score:           fact.Score,
			SourceEpisodeID: fact.SourceEpisodeID,
			SourceKind:      fact.SourceKind,
			ValidAt:         fact.ValidAt,
		})
	}
	return converted
}

func workspaceGuidance(workspaceRootPath string) []string {
	return []string{
		"Do all document work — build, edit, and deliver — directly in ~/documents/; save finished documents (Word, PDF, Excel, slides) as ~/documents/<name>.<ext> so a later edit or delete task finds them with ls ~/documents.",
		filepath.Join(workspaceRootPath, ".blueclaw") + " is service-owned runtime state and is normally not writable from terminal tools.",
	}
}

func personAccessForLaunch(request TaskLaunchRequest) policy.PersonAccess {
	personAccess := request.PersonAccess
	if strings.TrimSpace(personAccess.PersonID) == "" {
		personAccess.PersonID = strings.TrimSpace(request.RequesterPersonID)
	}
	return personAccess
}

func (taskLauncher *TaskLauncher) toolCallGateFor(turnContext approvalgate.TurnContext) toolcontract.ToolCallGate {
	if taskLauncher.rehearsal != nil {
		return heldEffectGate{}
	}
	return taskLauncher.approvalGate.TurnGate(turnContext)
}

func (taskLauncher *TaskLauncher) skillsForLaunch(request TaskLaunchRequest, profileName string) []agentcontract.SkillInstruction {
	return taskLauncher.toolCatalogBuilder.skillsFor(taskLauncher.toolCatalogRequestForLaunch(request, profileName))
}
