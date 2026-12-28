//go:build !nobundledharness

package e2e

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yeomyeonggeori/blueclaw/agenttest"
	"github.com/yeomyeonggeori/blueclaw/internal/acpsession"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/approvalreply"
	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueclaw/internal/connectors"
	"github.com/yeomyeonggeori/blueclaw/internal/harnessdriver"
	"github.com/yeomyeonggeori/blueclaw/internal/identity"
	"github.com/yeomyeonggeori/blueclaw/internal/inboundengagement"
	"github.com/yeomyeonggeori/blueclaw/internal/launchfailure"
	"github.com/yeomyeonggeori/blueclaw/internal/llm"
	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueclaw/internal/policy"
	"github.com/yeomyeonggeori/blueclaw/internal/reply"
	"github.com/yeomyeonggeori/blueclaw/internal/security"
	"github.com/yeomyeonggeori/blueclaw/internal/skill"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/bluecollar/approval"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/bluecollar/turnoptions"
	"github.com/yeomyeonggeori/bluememo"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type VirtualSessionScenario struct {
	Name                      string
	ProfileName               string
	ArtifactDirectoryPath     string
	LanguageModel             llm.LanguageModelProvider
	EmbeddingProvider         llm.EmbeddingProvider
	EmbeddingModel            string
	IntakeLanguageModel       llm.LanguageModelProvider
	LowLanguageModel          llm.LanguageModelProvider
	XLowLanguageModel         llm.LanguageModelProvider
	MediumLanguageModel       llm.LanguageModelProvider
	HighLanguageModel         llm.LanguageModelProvider
	XHighLanguageModel        llm.LanguageModelProvider
	MaxLanguageModel          llm.LanguageModelProvider
	DisableScriptedModel      bool
	UseLooseAssertions        bool
	FailOnLanguageModelError  bool
	SkillDirectoryPaths       []string
	PluginSkillDocuments      map[string]string
	Skills                    []agentcontract.SkillInstruction
	AllowedTools              []string
	CapabilityToolNames       []string
	CapabilityToolDescriptors []agentruntime.CapabilityToolDescriptor
	InitialToolNames          []string
	InitialMemoryFacts        []VirtualMemoryFact
	RouterRequiredEvidence    []string
	RouterTaskShape           agentcontract.TaskShape
	RouterTaskLevel           string
	XLowTierVisionFallback    bool
	AddressingResponse        string
	RouterSkillNames          []string
	ScriptedExecutionPlan     *agentcontract.ExecutionPlan
	TurnOptions               turnoptions.TurnOptions
	ProgressWriter            io.Writer
	WritableWorkspacePaths    []string
	InitialWorkspaceFiles     map[string]string
	RequesterIsAdmin          bool
	InitialTaskBusinesses     []string
	InitialTaskTypes          []string
	UnreachableToolNames      []string
	AgentIdentity             agentcontract.AgentIdentity
	IsDeliveredOverACP        bool
	RecordCatalogURL          string
	SessionServers            []VirtualSessionServer
	Turns                     []VirtualTurn
	DecisionModel             model.DecisionModel
	ConfigureToolCatalog      func(*agentruntime.ToolCatalogBuilder)
}

var virtualCanonicalMessageToolNames = []string{
	"message_context",
	"message_search",
	"message_send",
	"message_update",
	"message_delete",
}

var virtualGeneratedDescriptorToolNames = []string{
	"message_context",
	"message_search",
	"message_send",
	"message_update",
	"message_delete",
	"document_read",
	"image_read",
	"browser_read",
	"browser_act",
	"browser_handoff",
	"task_vocabulary_set",
	virtualChannelArchiveToolName,
	virtualChannelRestoreToolName,
}

var virtualGeneratedResultContractToolNames = []string{
	"task_add",
	virtualCRMImportToolName,
	"task_list",
	"task_update",
	"task_delete",
	"event_add",
	"event_list",
	"event_update",
	"event_delete",
	"web_search",
	"schedule_list",
	"schedule_create",
	"schedule_update",
	"schedule_cancel",
	virtualPersonaProfileGetToolName,
	virtualPersonaProfileUpdateToolName,
}

// ScenarioCapabilityCatalogVariable names the capability tool catalog a host
// offers these scenarios. The tools are a product's, not this runtime's, so a
// standalone checkout is offered none and the scenarios say so and skip.
const ScenarioCapabilityCatalogVariable = "BLUECLAW_SCENARIO_CAPABILITY_CATALOG"

var virtualCanonicalCapabilityToolDescriptorByName = loadScenarioCapabilityToolDescriptors()

func scenarioCapabilityCatalogPath() string {
	return strings.TrimSpace(os.Getenv(ScenarioCapabilityCatalogVariable))
}

func scenarioCapabilityToolNames() []string {
	toolNames := append([]string{}, virtualGeneratedDescriptorToolNames...)
	return append(toolNames, virtualGeneratedResultContractToolNames...)
}

// ScenarioCapabilityAvailability separates a host that offered no catalog, which
// finds none of these tools, from one that offered a catalog carrying some and
// not the rest.
func ScenarioCapabilityAvailability() (found []string, missing []string) {
	descriptors := virtualCanonicalCapabilityToolDescriptorByName
	found = []string{}
	missing = []string{}
	for _, toolName := range scenarioCapabilityToolNames() {
		if _, isFound := descriptors[toolName]; !isFound {
			missing = append(missing, toolName)
			continue
		}
		found = append(found, toolName)
	}
	return found, missing
}

func loadScenarioCapabilityToolDescriptors() map[string]agentruntime.CapabilityToolDescriptor {
	descriptors := map[string]agentruntime.CapabilityToolDescriptor{}
	catalogPath := scenarioCapabilityCatalogPath()
	if catalogPath == "" {
		return descriptors
	}
	document, errorValue := os.ReadFile(catalogPath)
	if errorValue != nil {
		panic(fmt.Errorf("%s names %s, which cannot be read: %w", ScenarioCapabilityCatalogVariable, catalogPath, errorValue))
	}
	var catalog struct {
		Tools []agentruntime.CapabilityToolDescriptor `json:"tools"`
	}
	if errorValue := json.Unmarshal(document, &catalog); errorValue != nil {
		panic(fmt.Errorf("%s names %s, which is not a capability tool catalog: %w", ScenarioCapabilityCatalogVariable, catalogPath, errorValue))
	}
	for _, descriptor := range catalog.Tools {
		descriptors[descriptor.Name] = descriptor
	}
	return descriptors
}

type VirtualResponseExpectation string

const (
	VirtualResponseReply            VirtualResponseExpectation = "reply"
	VirtualResponseIgnore           VirtualResponseExpectation = "ignore"
	VirtualResponseIgnoreOrReact    VirtualResponseExpectation = "ignore_or_react"
	VirtualResponseReact            VirtualResponseExpectation = "react"
	VirtualResponseBackgroundAction VirtualResponseExpectation = "background_action"
)

type VirtualTurn struct {
	Prompt                       string
	BeforeReplyMessages          []string
	IsThread                     *bool
	ExpectedResponse             VirtualResponseExpectation
	ConversationType             string
	ChannelID                    string
	ChannelName                  string
	ReplyTargetID                string
	Addressing                   connectors.AddressingMetadata
	InputAttachments             []connectors.InputAttachment
	ContextMessages              []connectors.VisibleContextMessage
	ContextMaterials             []connectors.InputAttachment
	ActionResponses              []string
	ExpectedChangesResponses     []string
	ChangeCheckAnswers           []map[string]any
	RouterRequiredEvidence       []string
	RouterTaskShape              agentcontract.TaskShape
	RouterApproval               string
	RouterChoice                 string
	ReadsNoIntakeDecision        bool
	AnswersApprovalHold          bool
	FiresDueApprovedSchedules    bool
	RunsScheduledRun             bool
	RepliesInDirectMessage       bool
	ExpectedSelectedSkills       []string
	ExpectedToolCalls            []string
	ExpectedAnyToolCalls         []string
	ExpectedExposedTools         []string
	ForbiddenExposedTools        []string
	ExpectedValidityReviewPassed bool
	ExpectedEvents               []string
	ExpectedToolCallCounts       map[string]int
	ExpectedEventCounts          []VirtualEventCount
	ExpectedAttachments          []string
	ExpectedAttachmentFiles      []VirtualAttachmentFileExpectation
	ExpectedWorkspaceFiles       []VirtualWorkspaceFileExpectation
	ForbiddenWorkspaceFiles      []string
	ExpectedModelContexts        []string
	SteerAfterFirstAction        string
	ForbiddenModelContexts       []string
	ExpectedReplyTargetID        string
	ExpectedReplyFragments       []string
	ExpectedChoiceLabels         []string
	ForbiddenReplyFragments      []string
	MinimumReplyLength           int
	ExpectedSequence             []string
	ExpectedCheckpointReplies    []string
	ForbiddenEvents              []string
	ExpectedTaskStatus           task.TaskStatus
	AllowedTaskStatuses          []task.TaskStatus
	ForbidToolCalls              bool
}

type VirtualEventCount struct {
	Name         string
	BodyFragment string
	Count        int
	MinCount     int
	MaxCount     int
}

func (expectedEventCount VirtualEventCount) isSatisfiedBy(actualCount int) bool {
	if expectedEventCount.MaxCount > 0 && actualCount > expectedEventCount.MaxCount {
		return false
	}
	if expectedEventCount.MinCount > 0 || expectedEventCount.MaxCount > 0 {
		return actualCount >= expectedEventCount.MinCount
	}
	return actualCount == expectedEventCount.Count
}

func (expectedEventCount VirtualEventCount) describeAgainst(actualCount int) string {
	if expectedEventCount.MaxCount > 0 {
		return fmt.Sprintf("expected %d..%d actual=%d fragment=%q", expectedEventCount.MinCount, expectedEventCount.MaxCount, actualCount, expectedEventCount.BodyFragment)
	}
	if expectedEventCount.MinCount > 0 {
		return fmt.Sprintf("expected>=%d actual=%d fragment=%q", expectedEventCount.MinCount, actualCount, expectedEventCount.BodyFragment)
	}
	return fmt.Sprintf("expected=%d actual=%d fragment=%q", expectedEventCount.Count, actualCount, expectedEventCount.BodyFragment)
}

type VirtualWorkspaceFileExpectation struct {
	PathGlob           string
	ContainsFragments  []string
	ForbiddenFragments []string
	FragmentCounts     map[string]int
}

type VirtualAttachmentFileExpectation struct {
	Suffix            string
	ContainsFragments []string
}

type VirtualSessionResult struct {
	ScenarioName          string
	ArtifactDirectoryPath string
	TurnResults           []VirtualTurnResult
}

type VirtualTurnResult struct {
	Handled                 bool
	Ignored                 bool
	Reason                  string
	DidReply                bool
	Reactions               []connectors.ReactionTarget
	TaskRunID               string
	TaskStatus              task.TaskStatus
	FailureReason           string
	FinishMessage           string
	ChoiceLabels            []string
	ReplyTargetID           string
	Attachments             []toolcontract.FileAttachment
	Events                  []task.TaskEvent
	LanguageModelCallEvents []VirtualLanguageModelCallEvent
	InformationalAssertions []VirtualInformationalAssertion
	ModelContext            string
	ModelImagePartCount     int
	UserModelImagePartCount int
}

type VirtualLanguageModelCallEvent struct {
	Kind                       string                          `json:"kind"`
	SchemaName                 string                          `json:"schemaName,omitempty"`
	Provider                   string                          `json:"provider,omitempty"`
	Model                      string                          `json:"model,omitempty"`
	SelectedBackend            string                          `json:"selectedBackend,omitempty"`
	FinishReason               string                          `json:"finishReason,omitempty"`
	LatencyMS                  int64                           `json:"latencyMs"`
	PromptBytes                int                             `json:"promptBytes"`
	ContentBytes               int                             `json:"contentBytes"`
	UsedFallback               bool                            `json:"usedFallback,omitempty"`
	PromptTokens               int64                           `json:"promptTokens,omitempty"`
	CompletionTokens           int64                           `json:"completionTokens,omitempty"`
	TotalTokens                int64                           `json:"totalTokens,omitempty"`
	IsError                    bool                            `json:"isError,omitempty"`
	Error                      string                          `json:"error,omitempty"`
	ResponseContent            string                          `json:"responseContent,omitempty"`
	ToolCalls                  []llm.ChatCompletionToolCall    `json:"toolCalls,omitempty"`
	IsDeadlineExceeded         bool                            `json:"isDeadlineExceeded,omitempty"`
	WasCorrected               bool                            `json:"wasCorrected,omitempty"`
	StructuredOutputCorrection *llm.StructuredOutputCorrection `json:"-"`
}

type VirtualInformationalAssertion struct {
	Name      string `json:"name"`
	Satisfied bool   `json:"satisfied"`
	Detail    string `json:"detail"`
}

type VirtualSessionHarness struct {
	scenario         VirtualSessionScenario
	artifactPath     string
	workspacePath    string
	scriptedModel    *agenttest.ScriptedLanguageModel
	turnScript       *scenarioTurnScript
	changeChecks     *scenarioChangeChecks
	requestRecorder  virtualLanguageModelRequestRecorder
	callRecorder     virtualLanguageModelCallRecorder
	taskRunService   *task.TaskRunService
	taskEventService *task.TaskEventService
	runtime          *connectors.ConnectorRuntime
	adapter          *virtualAdapter
	acpSession       *virtualACPSession
	cleanup          func()

	schedules      *virtualSchedules
	scheduleRunner agentruntime.ScheduleRunner

	taskLauncher       *agentruntime.TaskLauncher
	toolCatalogBuilder *agentruntime.ToolCatalogBuilder
	rehearser          *agentruntime.Rehearser
	capabilityService  *virtualCapabilityService
}

type virtualLanguageModelRequestRecorder interface {
	RequestCount() int
	RequestsSince(int) []llm.StructuredResponseRequest
}

type virtualLanguageModelCallRecorder interface {
	CallCount() int
	CallsSince(int) []VirtualLanguageModelCallEvent
}

type virtualObservedLanguageModel struct {
	provider llm.LanguageModelProvider
	store    *virtualLanguageModelObservationStore
}

type virtualLanguageModelObservationStore struct {
	mutex    sync.Mutex
	requests []llm.StructuredResponseRequest
	calls    []VirtualLanguageModelCallEvent
}

type virtualObservedRecoveryLanguageModel struct {
	*virtualObservedLanguageModel
}

type virtualObservedRemoteRecoveryLanguageModel struct {
	*virtualObservedLanguageModel
}

type virtualObservedLocalRecoveryLanguageModel struct {
	*virtualObservedLanguageModel
}

func newVirtualObservedLanguageModel(provider llm.LanguageModelProvider) llm.LanguageModelProvider {
	return newVirtualObservedLanguageModelWithStore(provider, &virtualLanguageModelObservationStore{})
}

func newVirtualObservedLanguageModelWithStore(provider llm.LanguageModelProvider, store *virtualLanguageModelObservationStore) llm.LanguageModelProvider {
	base := &virtualObservedLanguageModel{provider: provider, store: store}
	_, hasRecovery := provider.(llm.RecoveryResponder)
	_, hasLocalRecovery := provider.(llm.LocalRecoveryResponder)
	switch {
	case hasRecovery && hasLocalRecovery:
		return virtualObservedRecoveryLanguageModel{base}
	case hasRecovery:
		return virtualObservedRemoteRecoveryLanguageModel{base}
	case hasLocalRecovery:
		return virtualObservedLocalRecoveryLanguageModel{base}
	default:
		return base
	}
}

func (languageModel *virtualObservedLanguageModel) GenerateResponse(ctx context.Context, prompt string) (string, error) {
	startedAt := time.Now()
	reply, errorValue := languageModel.provider.GenerateResponse(ctx, prompt)
	languageModel.appendCall(virtualTextCallEvent("text", prompt, reply, startedAt, errorValue))
	return reply, errorValue
}

func (languageModel *virtualObservedLanguageModel) GenerateStructuredResponse(ctx context.Context, request llm.StructuredResponseRequest) (llm.StructuredResponse, error) {
	languageModel.appendRequest(request)
	startedAt := time.Now()
	response, errorValue := languageModel.provider.GenerateStructuredResponse(ctx, request)
	languageModel.appendCall(virtualStructuredCallEvent(request, response, startedAt, errorValue))
	return response, errorValue
}

func (languageModel *virtualObservedLanguageModel) TextChatCompleter() (llm.ChatCompleter, bool) {
	completer, isAvailable := llm.ResolveTextChatCompleter(languageModel.provider)
	if !isAvailable {
		return nil, false
	}
	return virtualObservedChatCompleter{languageModel: languageModel, delegate: completer}, true
}

func (languageModel *virtualObservedLanguageModel) RecoveryChatCompleter() (llm.RecoveryChatCompleter, bool) {
	completer, isAvailable := llm.ResolveRecoveryChatCompleter(languageModel.provider)
	if !isAvailable {
		return nil, false
	}
	return virtualObservedRecoveryChatCompleter{languageModel: languageModel, delegate: completer}, true
}

func (languageModel *virtualObservedLanguageModel) LocalRecoveryChatCompleter() (llm.LocalRecoveryChatCompleter, bool) {
	completer, isAvailable := llm.ResolveLocalRecoveryChatCompleter(languageModel.provider)
	if !isAvailable {
		return nil, false
	}
	return virtualObservedLocalRecoveryChatCompleter{languageModel: languageModel, delegate: completer}, true
}

type virtualObservedChatCompleter struct {
	languageModel *virtualObservedLanguageModel
	delegate      llm.ChatCompleter
}

type virtualObservedRecoveryChatCompleter struct {
	languageModel *virtualObservedLanguageModel
	delegate      llm.RecoveryChatCompleter
}

type virtualObservedLocalRecoveryChatCompleter struct {
	languageModel *virtualObservedLanguageModel
	delegate      llm.LocalRecoveryChatCompleter
}

func (completer virtualObservedChatCompleter) GenerateChatCompletion(ctx context.Context, request llm.ChatCompletionRequest) (llm.ChatCompletionResponse, error) {
	completer.languageModel.appendRequest(virtualStructuredRequestFromChat(request))
	startedAt := time.Now()
	response, errorValue := completer.delegate.GenerateChatCompletion(ctx, request)
	completer.languageModel.appendCall(virtualChatCallEvent("chat", request, response, startedAt, errorValue))
	return response, errorValue
}

func virtualStructuredRequestFromChat(request llm.ChatCompletionRequest) llm.StructuredResponseRequest {
	messages := make([]llm.Message, 0, len(request.Messages))
	for _, message := range request.Messages {
		messages = append(messages, llm.Message{Role: message.Role, Content: message.Content, Parts: message.Parts})
	}
	tools, _ := json.Marshal(request.Tools)
	return llm.StructuredResponseRequest{
		Messages: messages,
		StructuredOutputSchema: llm.StructuredOutputSchema{
			Name:               request.SchemaName,
			Document:           string(tools),
			IsStrictlyEnforced: true,
		},
		GenerationOptions: request.GenerationOptions,
	}
}

func (completer virtualObservedRecoveryChatCompleter) GenerateRecoveryChatCompletion(ctx context.Context, request llm.ChatCompletionRequest) (llm.ChatCompletionResponse, error) {
	startedAt := time.Now()
	response, errorValue := completer.delegate.GenerateRecoveryChatCompletion(ctx, request)
	completer.languageModel.appendCall(virtualChatCallEvent("recovery_chat", request, response, startedAt, errorValue))
	return response, errorValue
}

func (completer virtualObservedLocalRecoveryChatCompleter) GenerateLocalRecoveryChatCompletion(ctx context.Context, request llm.ChatCompletionRequest) (llm.ChatCompletionResponse, error) {
	startedAt := time.Now()
	response, errorValue := completer.delegate.GenerateLocalRecoveryChatCompletion(ctx, request)
	completer.languageModel.appendCall(virtualChatCallEvent("local_recovery_chat", request, response, startedAt, errorValue))
	return response, errorValue
}

func (languageModel *virtualObservedRecoveryLanguageModel) GenerateRecoveryResponse(ctx context.Context, prompt string) (string, error) {
	return languageModel.recoveryResponse(ctx, prompt)
}

func (languageModel *virtualObservedRecoveryLanguageModel) GenerateLocalRecoveryResponse(ctx context.Context, prompt string) (string, error) {
	return languageModel.localRecoveryResponse(ctx, prompt)
}

func (languageModel *virtualObservedRemoteRecoveryLanguageModel) GenerateRecoveryResponse(ctx context.Context, prompt string) (string, error) {
	return languageModel.recoveryResponse(ctx, prompt)
}

func (languageModel *virtualObservedLocalRecoveryLanguageModel) GenerateLocalRecoveryResponse(ctx context.Context, prompt string) (string, error) {
	return languageModel.localRecoveryResponse(ctx, prompt)
}

func (languageModel *virtualObservedLanguageModel) recoveryResponse(ctx context.Context, prompt string) (string, error) {
	recoveryProvider, isRecoveryProvider := languageModel.provider.(llm.RecoveryResponder)
	if !isRecoveryProvider {
		return languageModel.GenerateResponse(ctx, prompt)
	}
	startedAt := time.Now()
	reply, errorValue := recoveryProvider.GenerateRecoveryResponse(ctx, prompt)
	languageModel.appendCall(virtualTextCallEvent("recovery_text", prompt, reply, startedAt, errorValue))
	return reply, errorValue
}

func (languageModel *virtualObservedLanguageModel) localRecoveryResponse(ctx context.Context, prompt string) (string, error) {
	localRecoveryProvider, isLocalRecoveryProvider := languageModel.provider.(llm.LocalRecoveryResponder)
	if !isLocalRecoveryProvider {
		return languageModel.GenerateResponse(ctx, prompt)
	}
	startedAt := time.Now()
	reply, errorValue := localRecoveryProvider.GenerateLocalRecoveryResponse(ctx, prompt)
	languageModel.appendCall(virtualTextCallEvent("local_recovery_text", prompt, reply, startedAt, errorValue))
	return reply, errorValue
}

func (languageModel *virtualObservedLanguageModel) RequestCount() int {
	languageModel.store.mutex.Lock()
	defer languageModel.store.mutex.Unlock()
	return len(languageModel.store.requests)
}

func (languageModel *virtualObservedLanguageModel) RequestsSince(startIndex int) []llm.StructuredResponseRequest {
	languageModel.store.mutex.Lock()
	defer languageModel.store.mutex.Unlock()
	if startIndex < 0 || startIndex > len(languageModel.store.requests) {
		startIndex = 0
	}
	return append([]llm.StructuredResponseRequest{}, languageModel.store.requests[startIndex:]...)
}

func (languageModel *virtualObservedLanguageModel) CallCount() int {
	languageModel.store.mutex.Lock()
	defer languageModel.store.mutex.Unlock()
	return len(languageModel.store.calls)
}

func (languageModel *virtualObservedLanguageModel) CallsSince(startIndex int) []VirtualLanguageModelCallEvent {
	languageModel.store.mutex.Lock()
	defer languageModel.store.mutex.Unlock()
	if startIndex < 0 || startIndex > len(languageModel.store.calls) {
		startIndex = 0
	}
	return append([]VirtualLanguageModelCallEvent{}, languageModel.store.calls[startIndex:]...)
}

func (languageModel *virtualObservedLanguageModel) appendRequest(request llm.StructuredResponseRequest) {
	languageModel.store.mutex.Lock()
	defer languageModel.store.mutex.Unlock()
	languageModel.store.requests = append(languageModel.store.requests, request)
}

func (languageModel *virtualObservedLanguageModel) appendCall(callEvent VirtualLanguageModelCallEvent) {
	languageModel.store.mutex.Lock()
	defer languageModel.store.mutex.Unlock()
	markCorrectedVirtualCalls(languageModel.store.calls, callEvent)
	languageModel.store.calls = append(languageModel.store.calls, callEvent)
}

func markCorrectedVirtualCalls(calls []VirtualLanguageModelCallEvent, successfulCall VirtualLanguageModelCallEvent) {
	if successfulCall.IsError {
		return
	}
	for index := len(calls) - 1; index >= 0; index-- {
		if !virtualCallCorrectsError(calls[index], successfulCall) {
			return
		}
		calls[index].WasCorrected = true
	}
}

func virtualCallCorrectsError(errorCall VirtualLanguageModelCallEvent, successfulCall VirtualLanguageModelCallEvent) bool {
	if !errorCall.IsError || errorCall.StructuredOutputCorrection == nil {
		return false
	}
	if errorCall.SchemaName == "" || errorCall.Kind != successfulCall.Kind || errorCall.SchemaName != successfulCall.SchemaName {
		return false
	}
	return errorCall.Kind != "chat" || successfulCall.FinishReason == "tool_calls"
}

type imageRejectingLanguageModel struct {
	delegate llm.LanguageModelProvider
}

func (model imageRejectingLanguageModel) GenerateResponse(responseContext context.Context, prompt string) (string, error) {
	return model.delegate.GenerateResponse(responseContext, prompt)
}

func (model imageRejectingLanguageModel) GenerateStructuredResponse(responseContext context.Context, request llm.StructuredResponseRequest) (llm.StructuredResponse, error) {
	for _, message := range request.Messages {
		for _, part := range message.Parts {
			if part.Type == "image" {
				return llm.StructuredResponse{}, errors.New("text-only xlow model received an image part")
			}
		}
	}
	return model.delegate.GenerateStructuredResponse(responseContext, request)
}

func virtualStructuredCallEvent(request llm.StructuredResponseRequest, response llm.StructuredResponse, startedAt time.Time, errorValue error) VirtualLanguageModelCallEvent {
	callEvent := VirtualLanguageModelCallEvent{
		Kind:             "structured",
		SchemaName:       strings.TrimSpace(request.StructuredOutputSchema.Name),
		Provider:         response.ProviderName,
		Model:            response.ModelName,
		ResponseContent:  virtualTruncatedCallContent(response.Content),
		LatencyMS:        time.Since(startedAt).Milliseconds(),
		PromptBytes:      virtualStructuredRequestByteCount(request),
		ContentBytes:     len(response.Content),
		UsedFallback:     response.UsedFallback,
		PromptTokens:     response.Usage.PromptTokens,
		CompletionTokens: response.Usage.CompletionTokens,
		TotalTokens:      response.Usage.TotalTokens,
	}
	if errorValue != nil {
		callEvent.IsError = true
		callEvent.Error = virtualTruncatedCallError(errorValue)
		callEvent.IsDeadlineExceeded = errors.Is(errorValue, context.DeadlineExceeded)
		callEvent.StructuredOutputCorrection = virtualStructuredOutputCorrection(errorValue)
	}
	return callEvent
}

func virtualChatCallEvent(kind string, request llm.ChatCompletionRequest, response llm.ChatCompletionResponse, startedAt time.Time, errorValue error) VirtualLanguageModelCallEvent {
	callEvent := VirtualLanguageModelCallEvent{
		Kind:            kind,
		SchemaName:      virtualChatRequestSchemaName(request),
		Provider:        response.ProviderName,
		Model:           response.ModelName,
		SelectedBackend: response.SelectedBackend,
		FinishReason:    response.FinishReason,
		ResponseContent: virtualTruncatedCallContent(response.Message.Content),
		ToolCalls:       append([]llm.ChatCompletionToolCall{}, response.Message.ToolCalls...),
		LatencyMS:       time.Since(startedAt).Milliseconds(),
		PromptBytes:     virtualChatRequestByteCount(request),
		ContentBytes:    len(response.Message.Content),
		UsedFallback:    response.UsedFallback,
	}
	if errorValue != nil {
		callEvent.IsError = true
		callEvent.Error = virtualTruncatedCallError(errorValue)
		callEvent.IsDeadlineExceeded = errors.Is(errorValue, context.DeadlineExceeded)
		callEvent.StructuredOutputCorrection = virtualStructuredOutputCorrection(errorValue)
	}
	return callEvent
}

func virtualStructuredOutputCorrection(errorValue error) *llm.StructuredOutputCorrection {
	correction, isCorrectable := llm.StructuredOutputCorrectionFromError(errorValue)
	if !isCorrectable {
		return nil
	}
	return &correction
}

func virtualChatRequestSchemaName(request llm.ChatCompletionRequest) string {
	return strings.TrimSpace(request.SchemaName)
}

func virtualTextCallEvent(kind string, prompt string, reply string, startedAt time.Time, errorValue error) VirtualLanguageModelCallEvent {
	callEvent := VirtualLanguageModelCallEvent{
		Kind:            kind,
		LatencyMS:       time.Since(startedAt).Milliseconds(),
		PromptBytes:     len(prompt),
		ContentBytes:    len(reply),
		ResponseContent: virtualTruncatedCallContent(reply),
	}
	if errorValue != nil {
		callEvent.IsError = true
		callEvent.Error = virtualTruncatedCallError(errorValue)
	}
	return callEvent
}

func virtualStructuredRequestByteCount(request llm.StructuredResponseRequest) int {
	byteCount := 0
	for _, message := range request.Messages {
		byteCount += len(message.Content)
		for _, part := range message.Parts {
			byteCount += len(part.Text) + len(part.DataBase64)
		}
	}
	return byteCount
}

func virtualChatRequestByteCount(request llm.ChatCompletionRequest) int {
	byteCount := 0
	for _, message := range request.Messages {
		byteCount += len(message.Content)
	}
	return byteCount
}

func virtualTruncatedCallError(errorValue error) string {
	if errorValue == nil {
		return ""
	}
	errorText := strings.Join(strings.Fields(errorValue.Error()), " ")
	if len([]rune(errorText)) <= 300 {
		return errorText
	}
	return string([]rune(errorText)[:300])
}

func virtualTruncatedCallContent(content string) string {
	const maximumVirtualCallContentBytes = 64 * 1024
	if len(content) <= maximumVirtualCallContentBytes {
		return content
	}
	return content[:maximumVirtualCallContentBytes]
}

const defaultBuiltinScenarioName = "presentation_local_multiturn_success"

var builtinScenarioFactories = map[string]func(string) VirtualSessionScenario{
	"presentation":                                   PresentationLocalMultiturnSuccessScenario,
	defaultBuiltinScenarioName:                       PresentationLocalMultiturnSuccessScenario,
	"memory":                                         MemoryGuidedFollowupScenario,
	"memory_guided_followup":                         MemoryGuidedFollowupScenario,
	"steer_while_running_acceptance":                 SteerWhileRunningAcceptanceScenario,
	"request_revision_acceptance":                    RequestRevisionAcceptanceScenario,
	"plain_question_acceptance":                      PlainQuestionAcceptanceScenario,
	"web_search_acceptance":                          WebSearchAcceptanceScenario,
	"browser_form_acceptance":                        BrowserFormAcceptanceScenario,
	"browser_act_asked_first":                        BrowserActAskedFirstScenario,
	"browser_handoff":                                BrowserHandoffScenario,
	"tool_permission_hides_skill":                    ToolPermissionHidesSkillScenario,
	"file_write_acceptance":                          FileWriteAcceptanceScenario,
	"document_create_acceptance":                     DocumentCreateAcceptanceScenario,
	"schedule_create_acceptance":                     ScheduleCreateAcceptanceScenario,
	"schedule_lifecycle_acceptance":                  ScheduleLifecycleAcceptanceScenario,
	"calendar_event_lifecycle_acceptance":            CalendarEventLifecycleAcceptanceScenario,
	"calendar_false_finish_recovery_acceptance":      CalendarFalseFinishRecoveryAcceptanceScenario,
	"calendar_change_already_in_place":               CalendarChangeAlreadyInPlaceScenario,
	"calendar_read_question_with_write_hint":         CalendarReadQuestionWithWriteHintScenario,
	"change_check_recovery_acceptance":               ChangeCheckRecoveryAcceptanceScenario,
	"task_added_from_the_answer_to_what_to_add":      TaskAddedFromTheAnswerToWhatToAddScenario,
	"file_attachment_change_check":                   FileAttachmentChangeCheckScenario,
	"ambient_duty_calendar_acceptance":               AmbientDutyCalendarAcceptanceScenario,
	"ambient_duty_nothing_to_record":                 AmbientDutyNothingToRecordScenario,
	"ambient_duty_announcement_no_echo":              AmbientDutyAnnouncementNoEchoScenario,
	"ambient_task_capture_acceptance":                AmbientTaskCaptureAcceptanceScenario,
	"skill_lifecycle_acceptance":                     SkillLifecycleAcceptanceScenario,
	"plugin_skill_selected":                          PluginSkillSelectedScenario,
	"capability_question_acceptance":                 CapabilityQuestionAcceptanceScenario,
	"task_history_question_acceptance":               TaskHistoryQuestionAcceptanceScenario,
	"memory_explicit_tool_acceptance":                MemoryExplicitToolAcceptanceScenario,
	"persona_profile_update_acceptance":              PersonaProfileUpdateAcceptanceScenario,
	"failure_explanation_acceptance":                 FailureExplanationAcceptanceScenario,
	"one_time_schedule_acceptance":                   OneTimeScheduleAcceptanceScenario,
	"ask_choice_reply_acceptance":                    AskChoiceReplyAcceptanceScenario,
	"ask_choice_reply_over_acp":                      AskChoiceReplyOverACPScenario,
	"ask_choice_hold_acceptance":                     AskChoiceHoldAcceptanceScenario,
	"ask_choice_own_words_acceptance":                AskChoiceOwnWordsAcceptanceScenario,
	"ask_root_message_starts_a_task":                 AskRootMessageStartsATaskScenario,
	"ask_root_message_starts_a_task_over_acp":        AskRootMessageStartsATaskOverACPScenario,
	"dm_send_confirm_acceptance":                     DirectMessageSendConfirmAcceptanceScenario,
	"task_add_asked_first_acceptance":                TaskAddAskedFirstAcceptanceScenario,
	"external_server_tools_over_acp":                 ExternalServerToolsOverACPScenario,
	"external_server_asks_the_requester":             ExternalServerAsksTheRequesterScenario,
	"crm_import_from_attachment_acceptance":          CRMImportFromAttachmentAcceptanceScenario,
	"crm_import_from_unreadable_file":                CRMImportFromUnreadableFileScenario,
	"channel_post_acceptance":                        ChannelPostAcceptanceScenario,
	"channel_archive_acceptance":                     ChannelArchiveAcceptanceScenario,
	"channel_archive_refused_for_a_non_owner":        ChannelArchiveRefusedForANonOwnerScenario,
	"channel_restore_acceptance":                     ChannelRestoreAcceptanceScenario,
	"platform_message_edit_acceptance":               PlatformMessageEditAcceptanceScenario,
	"attachment_material_read":                       AttachmentMaterialReadScenario,
	"attachment_html_preview_recovery":               AttachmentHTMLPreviewRecoveryScenario,
	"attachment_html_previous_preview_recovery":      AttachmentHTMLPreviousPreviewRecoveryScenario,
	"attachment_current_image_input":                 AttachmentCurrentImageInputScenario,
	"xlow_image_vision_fallback":                     XLowImageVisionFallbackScenario,
	"host_update_now_acceptance":                     HostUpdateNowAcceptanceScenario,
	"host_update_off_hours_acceptance":               HostUpdateOffHoursAcceptanceScenario,
	"host_update_member_refused":                     HostUpdateMemberRefusedScenario,
	"scheduled_run_answered_by_its_schedule":         ScheduledRunAnsweredByItsScheduleScenario,
	"task_business_registration_admin":               TaskBusinessRegistrationAdminScenario,
	"task_business_registration_member_refused":      TaskBusinessRegistrationMemberRefusedScenario,
	"completed_meeting_from_earlier_message":         CompletedMeetingFromEarlierMessageScenario,
	"completed_meeting_record_unreachable":           CompletedMeetingRecordUnreachableScenario,
	"completed_meeting_for_an_unregistered_business": CompletedMeetingForAnUnregisteredBusinessScenario,
}

func BuiltinScenario(name string, artifactDirectoryPath string) (VirtualSessionScenario, error) {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		trimmedName = defaultBuiltinScenarioName
	}
	factory, isKnown := builtinScenarioFactories[trimmedName]
	if !isKnown {
		return VirtualSessionScenario{}, fmt.Errorf("unknown virtual session scenario: %s", name)
	}
	return factory(artifactDirectoryPath), nil
}

// BuiltinScenarioNames lists every name BuiltinScenario accepts, sorted, so a
// caller's --help output stays derived from this registry instead of a
// hand-kept copy.
func BuiltinScenarioNames() []string {
	names := make([]string, 0, len(builtinScenarioFactories))
	for name := range builtinScenarioFactories {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (scenario VirtualSessionScenario) NeedsLiveLanguageModel() bool {
	for _, virtualTurn := range scenario.Turns {
		if len(virtualTurn.ActionResponses) > 0 {
			return false
		}
	}
	return true
}

var virtualSessionAgentHarnessFactory harnessdriver.Factory

func UseAgentHarnessFactory(factory harnessdriver.Factory) {
	virtualSessionAgentHarnessFactory = factory
}

func RunVirtualSession(ctx context.Context, scenario VirtualSessionScenario) (VirtualSessionResult, error) {
	harness, errorValue := NewVirtualSessionHarness(scenario)
	if errorValue != nil {
		return VirtualSessionResult{}, errorValue
	}
	return harness.Run(ctx)
}

func NewVirtualSessionHarness(scenario VirtualSessionScenario) (*VirtualSessionHarness, error) {
	if virtualSessionAgentHarnessFactory == nil {
		return nil, errors.New("virtual session requires a registered agent harness factory")
	}
	if strings.TrimSpace(scenario.Name) == "" {
		return nil, errors.New("scenario name is required")
	}
	artifactPath, errorValue := prepareArtifactDirectory(scenario)
	if errorValue != nil {
		return nil, errorValue
	}
	workspacePath, errorValue := prepareNeutralWorkspace(artifactPath)
	if errorValue != nil {
		return nil, errorValue
	}
	if errorValue := materializeVirtualCapabilityCLI(workspacePath); errorValue != nil {
		return nil, errorValue
	}
	if errorValue := materializeInitialWorkspaceFiles(workspacePath, scenario.InitialWorkspaceFiles); errorValue != nil {
		return nil, errorValue
	}

	skillInstructions, errorValue := loadVirtualSkillInstructions(scenario, workspacePath)
	if errorValue != nil {
		return nil, errorValue
	}
	pluginSkillsPath, errorValue := prepareNeutralDirectory(filepath.Join(artifactPath, "plugin-skills"), "plugin-skills-")
	if errorValue != nil {
		return nil, errorValue
	}
	if errorValue := materializeInitialWorkspaceFiles(pluginSkillsPath, scenario.PluginSkillDocuments); errorValue != nil {
		return nil, errorValue
	}
	skillInstructions = append(skillInstructions, pluginSkillInstructions(pluginSkillsPath)...)

	taskEventService := task.NewTaskEventService()
	taskRunService := task.NewTaskRunService(taskEventService)
	scriptedModel := actionScriptedLanguageModelForScenario(scenario)
	baseLanguageModel := scenario.LanguageModel
	if scriptedModel != nil {
		baseLanguageModel = scriptedModel
	}
	if baseLanguageModel == nil {
		return nil, errors.New("virtual session requires a live language model or explicit scripted model responses")
	}
	observationStore := &virtualLanguageModelObservationStore{}
	languageModel := newVirtualObservedLanguageModelWithStore(baseLanguageModel, observationStore)
	lowLanguageModel := observedVirtualLanguageModelOrDefault(scenario.LowLanguageModel, languageModel, observationStore)
	xLowLanguageModel := observedVirtualLanguageModelOrDefault(scenario.XLowLanguageModel, languageModel, observationStore)
	mediumLanguageModel := observedVirtualLanguageModelOrDefault(scenario.MediumLanguageModel, languageModel, observationStore)
	highLanguageModel := observedVirtualLanguageModelOrDefault(scenario.HighLanguageModel, languageModel, observationStore)
	xHighLanguageModel := observedVirtualLanguageModelOrDefault(scenario.XHighLanguageModel, languageModel, observationStore)
	maxLanguageModel := observedVirtualLanguageModelOrDefault(scenario.MaxLanguageModel, languageModel, observationStore)
	intakeLanguageModel := observedVirtualLanguageModelOrDefault(scenario.IntakeLanguageModel, languageModel, observationStore)
	if scenario.XLowTierVisionFallback {
		xLowLanguageModel = llm.VisionFallbackProvider{
			TextOnlyModel: imageRejectingLanguageModel{delegate: xLowLanguageModel},
			VisionModel:   lowLanguageModel,
		}
	}
	instructionBundleLoader := virtualInstructionBundleLoader(skillInstructions, workspacePath)
	turnScript := scenarioTurnScriptFor(scriptedModel)
	changeChecks := &scenarioChangeChecks{}
	intakeDecisionModel := scenarioIntakeDecisionModel(scenario, turnScript, firstAvailableLanguageModel(intakeLanguageModel, highLanguageModel))
	scenarioReader := scenarioApprovalReplyReader(scenario, intakeDecisionModel)
	harnessDependencies := harnessdriver.Dependencies{
		TaskRunStore: taskRunService,
		TaskTierLanguageModels: agentcontract.TaskTierLanguageModels{
			Low:    lowLanguageModel,
			XLow:   xLowLanguageModel,
			Medium: mediumLanguageModel,
			High:   highLanguageModel,
			XHigh:  xHighLanguageModel,
			Max:    maxLanguageModel,
		},
		IntakeLanguageModelProvider: intakeLanguageModel,
		InstructionBundleLoader:     instructionBundleLoader,
		EmbeddingProvider:           scenario.EmbeddingProvider,
		EmbeddingModelName:          scenario.EmbeddingModel,
		DecisionModel:               scenarioHarnessDecisionModel(scenario, intakeDecisionModel, scenarioLoopDecisionModel(scenario, scriptedModel, changeChecks)),
	}
	agentHarness, skillRetriever := virtualSessionAgentHarnessFactory(harnessDependencies)

	identityService := identity.NewIdentityService(virtualPolicyProjection(scenario.RequesterIsAdmin))
	runtime := connectors.NewConnectorRuntime(identityService, agentHarness, taskRunService, taskEventService, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	adapter := &virtualAdapter{workspacePath: workspacePath}
	runtime.UseLaunchFailureCompleter(launchfailure.NewCompleter(taskRunService, highLanguageModel))
	runtime.UseReplyGenerator(reply.NewGenerator(highLanguageModel, instructionBundleLoader))
	runtime.UseGatewayDecider(inboundengagement.NewDecisionModelDecider(intakeDecisionModel, nil))
	runtime.UseApprovalReplyReader(scenarioReader)
	runtime.RegisterAdapter(adapter)
	runtime.UseWorkspaceID("e2e")
	runtime.UseWorkspaceRootPath(workspacePath)
	runtime.UseAllowedToolNames(allowedToolsOrDefault(scenario.AllowedTools))
	terminalService := security.NewShellService(terminalConfiguration(workspacePath))
	runtime.UseTerminalService(terminalService)
	runtime.UseWorkspaceActorFactory(security.NewDirectWorkspaceActorFactory(terminalService))
	runtime.UseTaskRunService(taskRunService)
	cleanup := func() {
		os.Remove(workspacePath)
		os.Remove(pluginSkillsPath)
	}
	var capabilityClient capability.Client
	var capabilityService *virtualCapabilityService
	capabilityDescriptors := virtualCapabilityToolDescriptors(scenario)
	if len(capabilityDescriptors) > 0 {
		var capabilityCleanup func()
		var errorValue error
		capabilityClient, capabilityService, capabilityCleanup, errorValue = startVirtualCapabilityServer(capabilityDescriptors, workspacePath, scenario)
		if errorValue != nil {
			return nil, errorValue
		}
		runtime.UseCapabilityToolDescriptors(capabilityClient, capabilityDescriptors)
		cleanup = closingBoth(capabilityCleanup, cleanup)
	}

	memoryStores := openVirtualMemory(workspacePath)
	if errorValue := seedVirtualMemory(context.Background(), memoryStores, scenario.InitialMemoryFacts); errorValue != nil {
		cleanup()
		return nil, errorValue
	}
	toolCatalogBuilder := virtualToolCatalogBuilder(
		scenario,
		workspacePath,
		taskRunService,
		terminalService,
		memoryStores,
		capabilityClient,
		skillRetriever,
		instructionBundleLoader,
		agentHarness,
	)
	virtualTaskLauncher := agentruntime.NewTaskLauncher(agentHarness, taskRunService, toolCatalogBuilder)
	virtualApprovalGate := approvalgate.New(taskRunService)
	virtualApprovalGate.UseQuestionWorder(approval.NewWorder(highLanguageModel))
	virtualApprovalGate.UseApprovalTargetResolver(agentruntime.NewCapabilityApprovalTargetResolver(capabilityClient))
	schedules := &virtualSchedules{}
	virtualApprovalGate.UseSchedules(schedules)
	runtime.UseApprovalGate(virtualApprovalGate)
	useVirtualDirectMessages(runtime, identityService)
	sessionRoutes := acpsession.NewSessionRoutes(slog.New(slog.NewTextHandler(io.Discard, nil)))
	virtualApprovalGate.UseQuestionPoster(approvalgate.PosterRoutedBy(sessionRoutes, runtime.ThreadQuestionPoster()))
	virtualTaskLauncher.UseApprovalGate(virtualApprovalGate)
	virtualTaskLauncher.UseLaunchFailureCompleter(launchfailure.NewCompleter(taskRunService, highLanguageModel))
	virtualTaskLauncher.UseRequesterEmailResolver(identityService)
	agentIdentity := func() agentcontract.AgentIdentity { return scenario.AgentIdentity }
	virtualTaskLauncher.UseAgentIdentityProvider(agentIdentity)
	runtime.UseAgentIdentityProvider(agentIdentity)
	runtime.UseTaskLauncher(virtualTaskLauncher)
	var acpSession *virtualACPSession
	if scenario.IsDeliveredOverACP {
		var errorValue error
		mcpServers, stopServing := virtualSessionMCPServers(scenario.RecordCatalogURL, scenario.SessionServers)
		cleanup = closingBoth(stopServing, cleanup)
		acpSession, errorValue = openVirtualACPSession(acpsession.Collaborators{
			TaskLauncher: virtualTaskLauncher,
			Directory:    identityService,
			SessionTurns: runtime,
			TaskRunStore: taskRunService,
		}, sessionRoutes, virtualConversationID, mcpServers)
		if errorValue != nil {
			cleanup()
			return nil, errorValue
		}
		cleanup = closingBoth(acpSession.close, cleanup)
	}

	return &VirtualSessionHarness{
		scenario:         scenario,
		artifactPath:     artifactPath,
		workspacePath:    workspacePath,
		scriptedModel:    scriptedModel,
		turnScript:       turnScript,
		changeChecks:     changeChecks,
		requestRecorder:  virtualRequestRecorder(languageModel),
		callRecorder:     virtualCallRecorder(languageModel),
		taskRunService:   taskRunService,
		taskEventService: taskEventService,
		runtime:          runtime,
		adapter:          adapter,
		acpSession:       acpSession,
		cleanup:          cleanup,

		schedules:      schedules,
		scheduleRunner: agentruntime.NewScheduleRunner(virtualTaskLauncher),

		taskLauncher:       virtualTaskLauncher,
		toolCatalogBuilder: toolCatalogBuilder,
		rehearser:          agentruntime.NewRehearser(virtualTaskLauncher, virtualRehearsalStage(harnessDependencies, highLanguageModel)),
		capabilityService:  capabilityService,
	}, nil
}

const virtualConversationID = "virtual-conversation-1"

func closingBoth(first func(), second func()) func() {
	return func() {
		first()
		second()
	}
}

func observedVirtualLanguageModelOrDefault(provider llm.LanguageModelProvider, defaultProvider llm.LanguageModelProvider, store *virtualLanguageModelObservationStore) llm.LanguageModelProvider {
	if provider == nil {
		return defaultProvider
	}
	return newVirtualObservedLanguageModelWithStore(provider, store)
}

func virtualInstructionBundleLoader(baseSkillInstructions []agentcontract.SkillInstruction, workspacePath string) func() agentcontract.InstructionBundle {
	return func() agentcontract.InstructionBundle {
		skillInstructions := append([]agentcontract.SkillInstruction{}, baseSkillInstructions...)
		skillInstructions = append(skillInstructions, loadVirtualUserManagedSkills(workspacePath)...)
		return agentcontract.InstructionBundle{Skills: skillInstructions}
	}
}

func loadVirtualUserManagedSkills(workspacePath string) []agentcontract.SkillInstruction {
	userManagedSkillRootPath := filepath.Join(workspacePath, ".agents", "skills")
	entries, errorValue := os.ReadDir(userManagedSkillRootPath)
	if errorValue != nil {
		return nil
	}
	skillInstructions := []agentcontract.SkillInstruction{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillBundle, errorValue := (skill.SkillLoader{}).LoadSkillBundle(filepath.Join(userManagedSkillRootPath, entry.Name()))
		if errorValue != nil {
			continue
		}
		skillInstructions = append(skillInstructions, skillInstructionFromBundle(skillBundle))
	}
	return skillInstructions
}

func virtualToolCatalogBuilder(
	scenario VirtualSessionScenario,
	workspacePath string,
	taskRunService *task.TaskRunService,
	terminalService *security.ShellService,
	memoryStores *memory.Stores,
	capabilityClient capability.Client,
	skillRetriever agentcontract.SkillRetriever,
	instructionBundleLoader func() agentcontract.InstructionBundle,
	agentHarness agentcontract.Harness,
) *agentruntime.ToolCatalogBuilder {
	toolCatalogBuilder := agentruntime.NewToolCatalogBuilder()
	toolCatalogBuilder.UseAllowedToolNamesByProfile(nil, allowedToolsOrDefault(scenario.AllowedTools))
	toolCatalogBuilder.UseWorkspaceRootPath(workspacePath)
	toolCatalogBuilder.UseTerminalService(terminalService)
	toolCatalogBuilder.UseWorkspaceActorFactory(security.NewDirectWorkspaceActorFactory(terminalService))
	toolCatalogBuilder.UseTaskRunService(taskRunService)
	toolCatalogBuilder.UseMemoryStores(memoryStores, nil)
	toolCatalogBuilder.UseSkillSearch(skillRetriever, instructionBundleLoader)
	toolCatalogBuilder.UseSkillChangeHandler(func(contextValue context.Context) {
		if skillRetriever == nil {
			return
		}
		skillRetriever.Refresh(contextValue, instructionBundleLoader().Skills)
	})
	if descriptors := virtualCapabilityToolDescriptors(scenario); len(descriptors) > 0 {
		toolCatalogBuilder.UseCapabilityToolDescriptors(capabilityClient, descriptors)
	}
	serveScriptHost(toolCatalogBuilder)
	if scenario.ConfigureToolCatalog != nil {
		scenario.ConfigureToolCatalog(toolCatalogBuilder)
	}
	return toolCatalogBuilder
}

func serveScriptHost(toolCatalogBuilder *agentruntime.ToolCatalogBuilder) {
	listener, errorValue := net.Listen("tcp", "127.0.0.1:0")
	if errorValue != nil {
		return
	}
	scriptHost := agentruntime.NewScriptHost()
	go func() { _ = http.Serve(listener, scriptHost.Handler()) }()
	toolCatalogBuilder.UseScriptHost(scriptHost, "http://"+listener.Addr().String())
}

func scenarioIntakeDecisionModel(scenario VirtualSessionScenario, turnScript *scenarioTurnScript, intakeLanguageModel model.LanguageModelProvider) model.DecisionModel {
	if scenario.DecisionModel != nil {
		return scenario.DecisionModel
	}
	return newScenarioDecisionModel(turnScript, intakeLanguageModel, scenario.AddressingResponse)
}

func scenarioApprovalReplyReader(scenario VirtualSessionScenario, intakeDecisionModel model.DecisionModel) approvalreply.Reader {
	if scenario.DecisionModel != nil {
		return approvalreply.NewDecisionModelReader(scenario.DecisionModel)
	}
	scriptedDecisionModel, _ := intakeDecisionModel.(*scenarioDecisionModel)
	return scenarioReplyReader{decisionModel: scriptedDecisionModel}
}

func scenarioLoopDecisionModel(scenario VirtualSessionScenario, scriptedModel *agenttest.ScriptedLanguageModel, changeChecks *scenarioChangeChecks) model.DecisionModel {
	if scenario.DecisionModel != nil {
		return scenario.DecisionModel
	}
	return scenarioChangeCheckModel(scriptedModel, changeChecks)
}

func virtualCapabilityToolNames(scenario VirtualSessionScenario) []string {
	toolNameByName := map[string]bool{}
	toolNames := []string{}
	addToolName := func(toolName string) {
		trimmedToolName := strings.TrimSpace(toolName)
		if trimmedToolName == "" || toolNameByName[trimmedToolName] {
			return
		}
		toolNameByName[trimmedToolName] = true
		toolNames = append(toolNames, trimmedToolName)
	}
	for _, toolName := range scenario.CapabilityToolNames {
		addToolName(toolName)
	}
	for _, toolDescriptor := range scenario.CapabilityToolDescriptors {
		addToolName(toolDescriptor.Name)
	}
	return toolNames
}

func catalogDescriptorsOfSkills(skillInstructions []agentcontract.SkillInstruction, servedToolNames []string) []agentruntime.CapabilityToolDescriptor {
	servedToolNames = slices.Concat(servedToolNames, agentruntime.KernelToolNames(), agentruntime.LocalToolNames())
	descriptors := []agentruntime.CapabilityToolDescriptor{}
	for _, skillInstruction := range skillInstructions {
		for _, toolName := range skillInstruction.ToolReferences {
			descriptor, isInCatalog := virtualCanonicalCapabilityToolDescriptor(toolName)
			if !isInCatalog || slices.Contains(servedToolNames, toolName) {
				continue
			}
			servedToolNames = append(servedToolNames, toolName)
			descriptors = append(descriptors, descriptor)
		}
	}
	return descriptors
}

func virtualCapabilityToolDescriptors(scenario VirtualSessionScenario) []agentruntime.CapabilityToolDescriptor {
	descriptorByName := map[string]agentruntime.CapabilityToolDescriptor{}
	for _, descriptor := range scenario.CapabilityToolDescriptors {
		descriptorByName[strings.TrimSpace(descriptor.Name)] = descriptor
	}
	descriptors := []agentruntime.CapabilityToolDescriptor{}
	for _, toolName := range virtualCapabilityToolNames(scenario) {
		descriptor := virtualCapabilityToolDescriptor(toolName)
		if configuredDescriptor, isFound := descriptorByName[toolName]; isFound {
			descriptor = mergeVirtualCapabilityToolDescriptor(descriptor, configuredDescriptor)
		}
		descriptors = append(descriptors, descriptor)
	}
	return append(descriptors, catalogDescriptorsOfSkills(scenario.Skills, virtualCapabilityToolNames(scenario))...)
}

func virtualCapabilityToolDescriptor(toolName string) agentruntime.CapabilityToolDescriptor {
	if descriptor, isFound := virtualGeneratedToolDescriptor(toolName); isFound {
		return descriptor
	}
	sideEffectClass := virtualCapabilitySideEffectClass(toolName)
	descriptor := agentruntime.CapabilityToolDescriptor{
		Name:              toolName,
		CanonicalName:     toolName,
		Namespace:         virtualCapabilityNamespace(toolName),
		ModelName:         toolName,
		ModelVisibility:   toolcontract.ToolVisibilityModel,
		Description:       "Virtual capability " + toolName,
		PrivacyClass:      "test",
		InputSchema:       json.RawMessage(virtualCapabilityInputSchema(toolName)),
		InputIntentSchema: virtualCapabilityInputIntentSchema(toolName),
		OutputSchema:      json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		ResultContract:    virtualCapabilityToolResultContract(toolName),
		PolicyResource:    "tool:" + toolName,
		SideEffectClass:   sideEffectClass,
		Availability:      agentruntime.CapabilityAvailability{State: "ok"},
		Idempotency:       agentruntime.CapabilityIdempotency{Scope: "operation"},
	}
	descriptor.CompletionEvidence = virtualCapabilityCompletionEvidence(toolName, sideEffectClass)
	return descriptor
}

func virtualCanonicalCapabilityToolDescriptor(toolName string) (agentruntime.CapabilityToolDescriptor, bool) {
	descriptor, isFound := virtualCanonicalCapabilityToolDescriptorByName[toolName]
	return descriptor, isFound
}

func virtualCatalogResultDeclares(toolName string, field string) bool {
	descriptor, isFound := virtualCanonicalCapabilityToolDescriptor(toolName)
	if !isFound || descriptor.ResultContract == nil {
		return false
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(descriptor.ResultContract.Schema, &schema) != nil {
		return false
	}
	_, isDeclared := schema.Properties[field]
	return isDeclared
}

func virtualGeneratedToolDescriptor(toolName string) (agentruntime.CapabilityToolDescriptor, bool) {
	if !slices.Contains(virtualGeneratedDescriptorToolNames, toolName) {
		return agentruntime.CapabilityToolDescriptor{}, false
	}
	return virtualCanonicalCapabilityToolDescriptor(toolName)
}

func virtualCapabilityCompletionEvidence(toolName string, sideEffectClass string) *agentruntime.CapabilityCompletionEvidence {
	if sideEffectClass == toolcontract.ToolSideEffectRead {
		return nil
	}
	return &agentruntime.CapabilityCompletionEvidence{Mode: "success", Action: toolName, TargetKind: virtualCapabilityNamespace(toolName)}
}

func mergeVirtualCapabilityToolDescriptor(base agentruntime.CapabilityToolDescriptor, override agentruntime.CapabilityToolDescriptor) agentruntime.CapabilityToolDescriptor {
	merged := base
	overlayNonZeroFields(reflect.ValueOf(&merged).Elem(), reflect.ValueOf(override))
	merged.Name = base.Name
	return merged
}

func overlayNonZeroFields(target reflect.Value, overlay reflect.Value) {
	for index := range target.NumField() {
		targetField, overlayField := target.Field(index), overlay.Field(index)
		switch {
		case overlayField.IsZero():
		case targetField.Kind() == reflect.Struct:
			overlayNonZeroFields(targetField, overlayField)
		default:
			targetField.Set(overlayField)
		}
	}
}

func virtualCapabilitySideEffectClass(toolName string) string {
	switch toolName {
	case "web_search", "image_read", "document_read", "task_list", "event_list", virtualPersonaProfileGetToolName:
		return toolcontract.ToolSideEffectRead
	case "task_delete", "event_delete", "message_delete":
		return toolcontract.ToolSideEffectDestructive
	case "message_send":
		return toolcontract.ToolSideEffectExternalSend
	default:
		return toolcontract.ToolSideEffectWorkspaceWrite
	}
}

func virtualCapabilityNamespace(toolName string) string {
	if descriptor, isFound := virtualCanonicalCapabilityToolDescriptor(toolName); isFound && strings.TrimSpace(descriptor.Namespace) != "" {
		return strings.TrimSpace(descriptor.Namespace)
	}
	if separator := strings.IndexByte(toolName, '.'); separator > 0 {
		return toolName[:separator]
	}
	return toolName
}

func firstVirtualString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func loadVirtualSkillInstructions(scenario VirtualSessionScenario, workspacePath string) ([]agentcontract.SkillInstruction, error) {
	skillInstructions := append([]agentcontract.SkillInstruction{}, scenario.Skills...)
	for _, sourceDirectoryPath := range scenario.SkillDirectoryPaths {
		trimmedSourceDirectoryPath := strings.TrimSpace(sourceDirectoryPath)
		if trimmedSourceDirectoryPath == "" {
			continue
		}
		destinationDirectoryPath := filepath.Join(workspacePath, "skills", filepath.Base(trimmedSourceDirectoryPath))
		if errorValue := copyDirectory(trimmedSourceDirectoryPath, destinationDirectoryPath); errorValue != nil {
			return nil, errorValue
		}
		skillBundle, errorValue := (skill.SkillLoader{}).LoadSkillBundle(destinationDirectoryPath)
		if errorValue != nil {
			return nil, errorValue
		}
		skillInstructions = append(skillInstructions, skillInstructionFromBundle(skillBundle))
	}
	return skillInstructions, nil
}

func pluginSkillInstructions(pluginSkillsPath string) []agentcontract.SkillInstruction {
	skillInstructions := []agentcontract.SkillInstruction{}
	for _, skillBundle := range skill.DiscoverPluginSkills(pluginSkillsPath).Bundles {
		skillInstructions = append(skillInstructions, skillInstructionFromBundle(skillBundle))
	}
	return skillInstructions
}

func skillInstructionFromBundle(skillBundle skill.SkillBundle) agentcontract.SkillInstruction {
	return agentcontract.SkillInstruction{
		Name:           skillBundle.Name,
		Description:    skillBundle.Description,
		Prompt:         strings.TrimSpace((skill.SkillPromptBuilder{}).BuildSkillPrompt([]skill.SkillBundle{skillBundle})),
		ToolReferences: skillBundle.ReferencedToolNames(),
		Source: agentcontract.InstructionSource{
			Path:      filepath.Join(skillBundle.DirectoryPath, "SKILL.md"),
			SkillName: skillBundle.Name,
			ByteSize:  fileSize(filepath.Join(skillBundle.DirectoryPath, "SKILL.md")),
			SHA256:    fileSHA256(filepath.Join(skillBundle.DirectoryPath, "SKILL.md")),
		},
	}
}

func copyDirectory(sourcePath string, destinationPath string) error {
	sourceInformation, errorValue := os.Stat(sourcePath)
	if errorValue != nil {
		return errorValue
	}
	if !sourceInformation.IsDir() {
		return errors.New("skill source path is not a directory: " + sourcePath)
	}
	return filepath.WalkDir(sourcePath, func(path string, directoryEntry os.DirEntry, walkError error) error {
		if walkError != nil {
			return walkError
		}
		relativePath, errorValue := filepath.Rel(sourcePath, path)
		if errorValue != nil {
			return errorValue
		}
		destination := filepath.Join(destinationPath, relativePath)
		if directoryEntry.IsDir() {
			return os.MkdirAll(destination, 0700)
		}
		content, errorValue := os.ReadFile(path)
		if errorValue != nil {
			return errorValue
		}
		information, errorValue := directoryEntry.Info()
		if errorValue != nil {
			return errorValue
		}
		if errorValue := os.WriteFile(destination, content, copiedFileMode(information.Mode())); errorValue != nil {
			return errorValue
		}
		return os.Chtimes(destination, information.ModTime(), information.ModTime())
	})
}

func copiedFileMode(sourceMode os.FileMode) os.FileMode {
	if sourceMode&0111 != 0 {
		return 0700
	}
	return 0600
}

func fileSize(path string) int {
	information, errorValue := os.Stat(path)
	if errorValue != nil {
		return 0
	}
	return int(information.Size())
}

func fileSHA256(path string) string {
	content, errorValue := os.ReadFile(path)
	if errorValue != nil {
		return ""
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func materializeInitialWorkspaceFiles(workspacePath string, documentsByPath map[string]string) error {
	for relativePath, document := range documentsByPath {
		localPath := filepath.Join(workspacePath, relativePath)
		if errorValue := os.MkdirAll(filepath.Dir(localPath), 0700); errorValue != nil {
			return errorValue
		}
		if errorValue := os.WriteFile(localPath, []byte(document), 0600); errorValue != nil {
			return errorValue
		}
	}
	return nil
}

func materializeVirtualCapabilityCLI(workspacePath string) error {
	toolDirectoryPath := filepath.Join(workspacePath, "tools")
	if errorValue := os.MkdirAll(toolDirectoryPath, 0700); errorValue != nil {
		return errorValue
	}
	return os.WriteFile(filepath.Join(toolDirectoryPath, "capability"), []byte(virtualCapabilityCLIDocument), 0700)
}

const virtualCapabilityCLIDocument = `#!/usr/bin/env python3
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

def main():
    command, arguments = parse_arguments(sys.argv[1:])
    endpoint = bridge_endpoint()
    if command == "catalog":
        write_json(get_json(endpoint, "/v1/capabilities"))
        return
    if command == "list":
        for descriptor in sorted(descriptors(endpoint), key=lambda item: item.get("name", "")):
            name = str(descriptor.get("name", "")).strip()
            if name:
                print(name)
        return
    if command == "describe":
        require_argument(arguments, "tool name")
        descriptor = find_descriptor(endpoint, arguments[0])
        if descriptor is None:
            raise SystemExit("capability not found: " + arguments[0])
        write_json(descriptor)
        return
    if command == "invoke":
        require_argument(arguments, "tool name")
        write_json(post_json(endpoint, "/v1/tools/" + urllib.parse.quote(arguments[0], safe="") + "/invoke", invoke_request(arguments[0], arguments[1:])))
        return
    if command == "render":
        require_argument(arguments, "tool name")
        request = invoke_request(arguments[0], arguments[1:])
        request["render"] = True
        write_json(post_json(endpoint, "/v1/tools/" + urllib.parse.quote(arguments[0], safe="") + "/invoke", request))
        return
    raise SystemExit("unknown command: " + command)

def parse_arguments(arguments):
    if not arguments:
        raise SystemExit("usage: capability catalog|list|describe|invoke|render ...")
    return arguments[0], arguments[1:]

def bridge_endpoint():
    endpoint = os.environ.get("CAPABILITY_BRIDGE_URL", "").strip().rstrip("/")
    if not endpoint:
        raise SystemExit("CAPABILITY_BRIDGE_URL is not set")
    return endpoint

def require_argument(arguments, label):
    if not arguments or not arguments[0].strip():
        raise SystemExit(label + " is required")

def descriptors(endpoint):
    document = get_json(endpoint, "/v1/capabilities")
    values = []
    for key in ("capabilities", "deviceCapabilities"):
        candidates = document.get(key)
        if isinstance(candidates, list):
            values.extend(item for item in candidates if isinstance(item, dict))
    return values

def find_descriptor(endpoint, tool_name):
    requested_name = tool_name.strip()
    for descriptor in descriptors(endpoint):
        if str(descriptor.get("name", "")).strip() == requested_name:
            return descriptor
    return None

def invoke_request(tool_name, arguments):
    if not arguments:
        input_document = {}
    else:
        input_document = parse_json_argument(" ".join(arguments))
    if isinstance(input_document, dict) and ("input" in input_document or "context" in input_document or "toolName" in input_document):
        request = dict(input_document)
        request["toolName"] = request.get("toolName") or tool_name
        return request
    return {"toolName": tool_name, "input": input_document}

def parse_json_argument(value):
    try:
        return json.loads(value)
    except json.JSONDecodeError as error:
        raise SystemExit("invalid JSON input: " + str(error)) from error

def get_json(endpoint, path):
    return request_json(endpoint + path, None)

def post_json(endpoint, path, document):
    return request_json(endpoint + path, document)

def request_json(url, document):
    data = None
    headers = {"Accept": "application/json"}
    if document is not None:
        data = json.dumps(document, ensure_ascii=False).encode("utf-8")
        headers["Content-Type"] = "application/json"
    request = urllib.request.Request(url, data=data, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=60) as response:
            return json.loads(response.read().decode("utf-8"))
    except urllib.error.HTTPError as error:
        message = error.read().decode("utf-8", errors="replace").strip()
        raise SystemExit("capability bridge returned " + str(error.code) + ": " + message) from error
    except urllib.error.URLError as error:
        raise SystemExit("capability bridge unavailable: " + str(error.reason)) from error

def write_json(document):
    print(json.dumps(document, ensure_ascii=False, indent=2, sort_keys=True))

if __name__ == "__main__":
    main()
`

type virtualCapabilityRecord struct {
	ID     string
	Values map[string]any
}

type virtualCapabilityService struct {
	mutex            sync.Mutex
	descriptors      []agentruntime.CapabilityToolDescriptor
	workspacePath    string
	tasks            []virtualCapabilityRecord
	events           []virtualCapabilityRecord
	schedules        []virtualCapabilityRecord
	calendarRevision int
	scheduleRevision int
	adminPersonIDs   map[string]bool
	taskVocabulary   virtualTaskVocabulary
	unreachableTools map[string]bool
}

func setOfNames(names []string) map[string]bool {
	set := map[string]bool{}
	for _, name := range names {
		if trimmedName := strings.TrimSpace(name); trimmedName != "" {
			set[trimmedName] = true
		}
	}
	return set
}

func startVirtualCapabilityServer(descriptors []agentruntime.CapabilityToolDescriptor, workspacePath string, scenario VirtualSessionScenario) (capability.Client, *virtualCapabilityService, func(), error) {
	service := &virtualCapabilityService{
		descriptors:      descriptors,
		workspacePath:    workspacePath,
		adminPersonIDs:   virtualAdminPersonIDs(scenario),
		taskVocabulary:   newVirtualTaskVocabulary(scenario.InitialTaskBusinesses, scenario.InitialTaskTypes),
		unreachableTools: setOfNames(scenario.UnreachableToolNames),
	}
	server := httptest.NewServer(http.HandlerFunc(service.handleRequest))
	return capability.Client{
		Endpoint:   server.URL,
		HTTPClient: server.Client(),
	}, service, server.Close, nil
}

func (service *virtualCapabilityService) handleRequest(responseWriter http.ResponseWriter, request *http.Request) {
	responseWriter.Header().Set("Content-Type", "application/json")
	if request.Method == http.MethodGet && request.URL.Path == "/v1/capabilities" {
		_, _ = responseWriter.Write([]byte(virtualCapabilityCatalogResponse(service.descriptors)))
		return
	}
	if request.Method != http.MethodPost || !strings.HasPrefix(request.URL.Path, "/v1/tools/") {
		http.Error(responseWriter, "unsupported virtual capability endpoint", http.StatusNotFound)
		return
	}
	toolName, endpoint, hasEndpoint := strings.Cut(strings.TrimPrefix(request.URL.Path, "/v1/tools/"), "/")
	if !hasEndpoint || !service.serves(toolName) {
		http.Error(responseWriter, "unknown virtual capability tool", http.StatusNotFound)
		return
	}
	requestBody, _ := io.ReadAll(request.Body)
	switch endpoint {
	case "invoke":
		_, _ = responseWriter.Write([]byte(service.response(toolName, requestBody)))
	case "target.resolve":
		_, _ = responseWriter.Write([]byte(service.targetResolveResponse(toolName, requestBody)))
	default:
		http.Error(responseWriter, "unsupported virtual capability endpoint", http.StatusNotFound)
	}
}

func (service *virtualCapabilityService) serves(toolName string) bool {
	return slices.ContainsFunc(service.descriptors, func(descriptor agentruntime.CapabilityToolDescriptor) bool {
		return descriptor.Name == toolName
	})
}

func (service *virtualCapabilityService) targetResolveResponse(toolName string, requestBody []byte) string {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	input := virtualCapabilityInput(requestBody)
	switch toolName {
	case "task_delete":
		return virtualCapabilityTargetResponse(toolName, service.tasks, input, "taskHint", "content", "task")
	case "event_delete":
		return virtualCapabilityTargetResponse(toolName, service.events, input, "eventHint", "title", "calendar event")
	case virtualHostUpdateToolName:
		return service.hostUpdateTargetResponse(requestBody)
	case virtualCRMImportToolName:
		return service.crmImportTargetResponse(requestBody)
	}
	return virtualCapabilityJSON(map[string]any{"provider": "virtual", "selectedBackend": "device", "toolName": toolName, "outcome": "succeeded", "status": "no_target", "result": map[string]any{}})
}

func virtualCapabilityTargetResponse(toolName string, records []virtualCapabilityRecord, input map[string]any, hintFieldName string, titleFieldName string, resourceName string) string {
	index := virtualCapabilityRecordIndexByHint(records, input, hintFieldName, titleFieldName)
	if index < 0 {
		return virtualCapabilityNotFound(toolName, resourceName)
	}
	record := records[index]
	return virtualCapabilityTargetResolved(toolName, map[string]any{
		"inputField": hintFieldName,
		"id":         record.ID,
		"title":      stringValue(record.Values[titleFieldName]),
		"startsAt":   stringValue(record.Values["startsAt"]),
	})
}

func virtualCapabilityTargetResolved(toolName string, target map[string]any) string {
	return virtualCapabilityJSON(map[string]any{"provider": "virtual", "selectedBackend": "device", "toolName": toolName, "outcome": "succeeded", "status": "resolved", "content": stringValue(target["title"]), "result": target})
}

func virtualCapabilityCatalogResponse(descriptors []agentruntime.CapabilityToolDescriptor) string {
	return virtualCapabilityJSON(capability.Registry{DeviceCapabilities: descriptors})
}

func (service *virtualCapabilityService) response(toolName string, requestBody []byte) string {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	if service.unreachableTools[toolName] {
		return virtualCapabilityUnreachable(toolName)
	}
	switch toolName {
	case "task_add", "task_list", "task_update", "task_delete":
		return service.taskResponse(toolName, requestBody)
	case virtualTaskVocabularyToolName:
		return service.taskVocabularyResponse(requestBody)
	case "event_add", "event_list", "event_update", "event_delete":
		return service.calendarResponse(toolName, requestBody)
	case "schedule_create", "schedule_list", "schedule_update", "schedule_cancel":
		return service.scheduleResponse(toolName, requestBody)
	case virtualHostUpdateToolName:
		return service.hostUpdateResponse(requestBody)
	case virtualCRMImportToolName:
		return service.crmImportResponse(requestBody)
	case virtualPersonaProfileGetToolName, virtualPersonaProfileUpdateToolName:
		return service.personaProfileResponse(toolName, requestBody)
	case "image_read":
		path := stringValue(virtualCapabilityInput(requestBody)["path"])
		content := virtualImageContent(service.workspacePath, path)
		result := map[string]any{"attachments": []map[string]any{{
			"devicePath":    path,
			"filename":      filepath.Base(path),
			"contentType":   "image/png",
			"sizeBytes":     len(content),
			"contentBase64": base64.StdEncoding.EncodeToString(content),
		}}, "path": path, "status": "ok"}
		return virtualCapabilityReadSuccess(toolName, "image loaded", result)
	case "document_read":
		path := stringValue(virtualCapabilityInput(requestBody)["path"])
		content, errorValue := virtualDocumentContent(service.workspacePath, path)
		if errorValue != nil {
			return virtualCapabilityInvalidInput(toolName, errorValue.Error())
		}
		result := map[string]any{
			"status":    "ok",
			"path":      path,
			"format":    "markdown",
			"content":   content,
			"warnings":  []string{},
			"truncated": false,
		}
		return virtualCapabilityReadSuccess(toolName, content, result)
	case "web_search":
		query := stringValue(virtualCapabilityInput(requestBody)["query"])
		answer := "BlueclawSearchStubToken virtual search result"
		result := map[string]any{
			"provider":          "virtual",
			"remoteLLMInvolved": false,
			"compatibility":     "native",
			"query":             query,
			"answer":            answer,
			"results": []map[string]any{{
				"title":   "BlueclawSearchStubToken result",
				"url":     "https://example.test/blueclaw-search-stub",
				"snippet": "Deterministic virtual search result for BlueclawSearchStubToken.",
			}},
		}
		return virtualCapabilitySuccess(toolName, result)
	case "browser_read", "browser_act":
		return virtualBrowserCommandsResponse(toolName, requestBody)
	case "browser_handoff":
		return virtualBrowserHandoffResponse(requestBody)
	case virtualChannelArchiveToolName, virtualChannelRestoreToolName:
		return virtualChannelArchiveResponse(toolName, requestBody)
	case "message_context":
		return virtualCapabilitySuccess(toolName, virtualMessageContextResult())
	case "message_search":
		return virtualCapabilitySuccess(toolName, virtualMessageSearchResult(requestBody))
	case "message_send":
		messageInput := virtualCapabilityInput(requestBody)
		if errorValue := validateVirtualMessageSendInput(messageInput); errorValue != nil {
			return virtualCapabilityInvalidInput(toolName, errorValue.Error())
		}
		if virtualCapabilityRequestNeedsApproval(requestBody) {
			return virtualCapabilityApprovalRequired(toolName)
		}
		messageID := "virtual-platform-message-001"
		result := map[string]any{"messageIDs": []string{messageID}, "deliveryStatus": "sent"}
		return virtualCapabilityChangeSuccess(toolName, "message", "sent", []string{messageID}, result)
	case "message_update":
		input := virtualCapabilityInput(requestBody)
		messageID := stringValue(input["messageID"])
		result := map[string]any{
			"messageID":      messageID,
			"deliveryStatus": "updated",
			"messageUpdated": strings.TrimSpace(stringValue(input["oldText"])) != "",
		}
		return virtualCapabilityChangeSuccess(toolName, "message", "updated", []string{messageID}, result)
	case "message_delete":
		if virtualCapabilityRequestNeedsApproval(requestBody) {
			return virtualCapabilityApprovalRequired(toolName)
		}
		messageIDs := stringSliceValue(virtualCapabilityInput(requestBody)["messageIDs"])
		result := map[string]any{"messageIDs": messageIDs, "deliveryStatus": "deleted"}
		return virtualCapabilityChangeSuccess(toolName, "message", "deleted", messageIDs, result)
	default:
		return virtualCapabilitySuccess(toolName, map[string]any{"toolName": toolName, "ok": true, "request": virtualCapabilityInput(requestBody)})
	}
}

const virtualSignupSnapshot = `{"success":true,"data":{"origin":"https://forms.example.test/signup","snapshot":"- textbox \"Name\" [ref=e2]\n- combobox \"Team\" [ref=e3]\n- button \"Send\" [ref=e1]"},"error":null}`

func virtualBrowserCommandsResponse(toolName string, requestBody []byte) string {
	commandLines := virtualCommandLines(virtualCapabilityInput(requestBody)["commands"])
	return virtualCapabilitySuccess(toolName, map[string]any{"output": virtualBrowserOutput(commandLines)})
}

func virtualCommandLines(value any) [][]string {
	lines, _ := value.([]any)
	commandLines := [][]string{}
	for _, line := range lines {
		commandLines = append(commandLines, stringSliceValue(line))
	}
	return commandLines
}

func virtualBrowserOutput(commandLines [][]string) string {
	blocks := []string{}
	for index, line := range commandLines {
		asked, _ := json.Marshal(line)
		blocks = append(blocks, fmt.Sprintf("[%d of %d] %s\n{\"success\":true,\"data\":{},\"error\":null}", index+1, len(commandLines), asked))
	}
	blocks = append(blocks, "the screen after the last act, read with [\"snapshot\",\"-i\"]:\n"+virtualSignupSnapshot)
	return strings.Join(blocks, "\n\n")
}

func virtualMessageContextResult() map[string]any {
	return map[string]any{
		"platform":                "mattermost",
		"conversationID":          "virtual-conversation-1",
		"conversationType":        "channel",
		"channelID":               "virtual-channel-1",
		"channelName":             "announcements",
		"replyTargetID":           "",
		"rootMessageID":           "",
		"currentMessageID":        "virtual-current-message-001",
		"requesterPersonID":       "virtual-requester-person",
		"requesterPlatformUserID": "virtual-requester-user",
		"botUserID":               "virtual-bot-user",
		"botUsername":             "internkim",
	}
}

func virtualMessageSearchResult(requestBody []byte) map[string]any {
	input := virtualCapabilityInput(requestBody)
	scope := firstVirtualString(stringValue(input["scope"]), "currentChannel")
	authoredBy := firstVirtualString(stringValue(input["authoredBy"]), "anyone")
	messageID := "virtual-platform-message-001"
	candidate := map[string]any{
		"messageID":  messageID,
		"channelID":  "virtual-channel-1",
		"userID":     "virtual-bot-user",
		"authoredBy": "assistant",
		"createdAt":  1,
		"deletable":  true,
	}
	if len(stringSliceValue(input["messageIDs"])) > 0 {
		candidate["text"] = virtualPlatformMessageText
	} else {
		candidate["preview"] = "virtual Mattermost message"
	}
	return map[string]any{
		"scope":      scope,
		"queries":    stringSliceValue(input["queries"]),
		"authoredBy": authoredBy,
		"messageIDs": []string{messageID},
		"candidates": []map[string]any{candidate},
		"hasMore":    false,
	}
}

const virtualPlatformMessageText = "공지: 오늘 오후 5시에 전체 공지 회의가 있습니다. 회의실은 3층입니다."

func virtualWorkspacePathToLocalPath(workspacePath string, virtualPath string) (string, error) {
	trimmedVirtualPath := strings.TrimSpace(virtualPath)
	if !strings.HasPrefix(trimmedVirtualPath, "/workspace/") {
		return "", errors.New("workspace path must be rooted at /workspace")
	}
	relativePath := filepath.Clean(strings.TrimPrefix(trimmedVirtualPath, "/workspace/"))
	if relativePath == "." || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(os.PathSeparator)) {
		return "", errors.New("workspace path escapes the workspace")
	}
	return filepath.Join(workspacePath, relativePath), nil
}

func validateVirtualMessageSendInput(input map[string]any) error {
	if strings.TrimSpace(stringValue(input["message"])) == "" {
		return errors.New("message is required")
	}
	switch stringValue(input["targetType"]) {
	case "directMessage":
	case "channel":
		if strings.TrimSpace(stringValue(input["channelName"])) == "" && strings.TrimSpace(stringValue(input["channelID"])) == "" {
			return errors.New("channelName or channelID is required for channel")
		}
	case "currentThread", "currentChannel":
	default:
		return errors.New("targetType is required")
	}
	return nil
}

func virtualCapabilityInputSchema(toolName string) string {
	if descriptor, isFound := virtualCanonicalCapabilityToolDescriptor(toolName); isFound {
		return string(descriptor.InputSchema)
	}
	return `{"type":"object"}`
}

func virtualCapabilityInputIntentSchema(toolName string) json.RawMessage {
	descriptor, isFound := virtualCanonicalCapabilityToolDescriptor(toolName)
	if !isFound {
		return nil
	}
	return descriptor.InputIntentSchema
}

func virtualCapabilityToolResultContract(toolName string) *agentruntime.CapabilityToolResultContract {
	if descriptor, isFound := virtualGeneratedToolDescriptor(toolName); isFound {
		return descriptor.ResultContract
	}
	if !slices.Contains(virtualGeneratedResultContractToolNames, toolName) {
		return nil
	}
	descriptor, isFound := virtualCanonicalCapabilityToolDescriptor(toolName)
	if !isFound || descriptor.ResultContract == nil {
		panic("generated capability result contract is missing: " + toolName)
	}
	return descriptor.ResultContract
}

func virtualImageContent(workspacePath string, path string) []byte {
	candidatePaths := []string{path, filepath.Join(workspacePath, "private", "people", "person-1", path)}
	if localPath, errorValue := virtualWorkspacePathToLocalPath(workspacePath, path); errorValue == nil {
		candidatePaths = append([]string{localPath}, candidatePaths...)
	}
	for _, candidatePath := range candidatePaths {
		if content, errorValue := os.ReadFile(candidatePath); errorValue == nil {
			return content
		}
	}
	return []byte("virtual-image")
}

func virtualDocumentContent(workspacePath string, path string) (string, error) {
	localPath, errorValue := virtualWorkspacePathToLocalPath(workspacePath, path)
	if errorValue != nil {
		return "", errorValue
	}
	if strings.EqualFold(filepath.Ext(localPath), ".docx") {
		return virtualDOCXContent(localPath)
	}
	content, errorValue := os.ReadFile(localPath)
	if errorValue != nil {
		return "", errorValue
	}
	return string(content), nil
}

func virtualDOCXContent(path string) (string, error) {
	reader, errorValue := zip.OpenReader(path)
	if errorValue != nil {
		return "", errorValue
	}
	defer reader.Close()
	content, errorValue := readDOCXEntry(reader, "word/document.xml")
	if errorValue != nil {
		return "", errorValue
	}
	return extractDOCXText(content)
}

func extractDOCXText(content []byte) (string, error) {
	decoder := xml.NewDecoder(strings.NewReader(string(content)))
	textParts := []string{}
	for {
		token, errorValue := decoder.Token()
		if errorValue == io.EOF {
			return strings.Join(textParts, " "), nil
		}
		if errorValue != nil {
			return "", errorValue
		}
		startElement, isStartElement := token.(xml.StartElement)
		if !isStartElement || startElement.Name.Local != "t" {
			continue
		}
		var text string
		if errorValue := decoder.DecodeElement(&text, &startElement); errorValue != nil {
			return "", errorValue
		}
		textParts = append(textParts, text)
	}
}

func (service *virtualCapabilityService) taskResponse(toolName string, requestBody []byte) string {
	input := virtualCapabilityInput(requestBody)
	if refusal, isRefused := service.refusedTaskLabel(toolName, input); isRefused {
		return refusal
	}
	switch toolName {
	case "task_add":
		if refusal, isRefused := service.refusedWorkForOthers(requestBody, input); isRefused {
			return refusal
		}
		taskID := fmt.Sprintf("task-%d", len(service.tasks)+1)
		record := virtualCapabilityRecord{ID: taskID, Values: virtualTaskResultFromAddInput(taskID, input)}
		service.tasks = append(service.tasks, record)
		return virtualCapabilityChangeSuccess(toolName, "task", "created", []string{record.ID}, record.Values)
	case "task_list":
		tasks := virtualCapabilityRecordValues(service.tasks)
		result := map[string]any{
			"tasks": tasks, "count": len(tasks), "unfinishedCount": virtualUnfinishedTaskCount(tasks), "scope": "virtual", "registeredLabels": service.taskVocabulary.registeredLabels(),
		}
		if virtualCatalogResultDeclares(toolName, "totalCount") {
			result["totalCount"] = len(tasks)
		}
		return virtualCapabilitySuccess(toolName, result)
	case "task_update":
		if len(input) < 2 {
			return virtualCapabilityInvalidInput(toolName, "at least one task field must be updated")
		}
		index := virtualCapabilityRecordIndexByHint(service.tasks, input, "taskHint", "content")
		if index < 0 {
			return virtualCapabilityNotFound(toolName, "task")
		}
		mergeVirtualCapabilityRecord(service.tasks[index].Values, virtualTaskResultFields(input))
		return virtualCapabilityChangeSuccess(toolName, "task", "updated", []string{service.tasks[index].ID}, service.tasks[index].Values)
	default:
		if virtualCapabilityRequestNeedsApproval(requestBody) {
			return virtualCapabilityApprovalRequired(toolName)
		}
		index := virtualCapabilityRecordIndexByHint(service.tasks, input, "taskHint", "content")
		if index < 0 {
			return virtualCapabilityNotFound(toolName, "task")
		}
		deletedRecord := service.tasks[index]
		service.tasks = append(service.tasks[:index], service.tasks[index+1:]...)
		return virtualCapabilityChangeSuccess(toolName, "task", "deleted", []string{deletedRecord.ID}, map[string]any{"taskID": deletedRecord.ID, "deleted": true})
	}
}

func virtualUnfinishedTaskCount(tasks []map[string]any) int {
	unfinishedCount := 0
	for _, taskValues := range tasks {
		if !slices.Contains([]string{"completed", "rejected", "stopped"}, stringValue(taskValues["status"])) {
			unfinishedCount++
		}
	}
	return unfinishedCount
}

func virtualTaskRegisteredLabels() map[string]any {
	labels := map[string]any{"businesses": []string{}, "types": []string{}, "sizes": []string{}, "statuses": []string{}}
	if _, isFound := virtualCanonicalCapabilityToolDescriptor("task_add"); !isFound {
		return labels
	}
	labels["sizes"] = virtualTaskEnumValues("task_add", "size")
	labels["statuses"] = virtualTaskEnumValues("task_update", "status")
	return labels
}

func virtualTaskEnumValues(toolName string, fieldName string) []string {
	descriptor, isFound := virtualCanonicalCapabilityToolDescriptor(toolName)
	if !isFound {
		return []string{}
	}
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if json.Unmarshal(descriptor.InputSchema, &schema) != nil {
		return []string{}
	}
	return append([]string{}, schema.Properties[fieldName].Enum...)
}

func virtualTaskResultFromAddInput(taskID string, input map[string]any) map[string]any {
	result := virtualTaskResultFields(input)
	result["taskID"] = taskID
	result["content"] = strings.TrimSpace(stringValue(input["title"]))
	return result
}

// A task is answered in the record's task shape, so the fields a caller writes
// come back under the names the record answers with.
func virtualTaskResultFields(input map[string]any) map[string]any {
	result := map[string]any{}
	if title := strings.TrimSpace(stringValue(input["title"])); title != "" {
		result["content"] = title
	}
	for _, fieldName := range []string{"business", "size", "status", "type"} {
		if value, isFound := input[fieldName]; isFound {
			result[fieldName] = value
		}
	}
	renameVirtualTaskDateFields(input)
	for _, fieldName := range []string{"startDate", "endDate"} {
		if value, isFound := input[fieldName]; isFound {
			result[fieldName] = value
		}
	}
	if participantNames := stringSliceValue(input["participantPersonHints"]); len(participantNames) > 0 {
		result["participantNames"] = participantNames
		result["ownerName"] = participantNames[0]
	}
	return result
}

// A task takes startsAt and endsAt and answers with startDate and endDate.
func renameVirtualTaskDateFields(values map[string]any) {
	for inputName, resultName := range map[string]string{"startsAt": "startDate", "endsAt": "endDate"} {
		if value, isFound := values[inputName]; isFound {
			values[resultName] = value
			delete(values, inputName)
		}
	}
}

func (service *virtualCapabilityService) calendarResponse(toolName string, requestBody []byte) string {
	input := virtualCapabilityInput(requestBody)
	requester := virtualCapabilityRequesterFromRequest(requestBody)
	switch toolName {
	case "event_add":
		eventID := fmt.Sprintf("calendar-event-%03d", len(service.events)+1)
		record := virtualCapabilityRecord{ID: eventID, Values: service.virtualCalendarEventValues(eventID, input, requester)}
		service.events = append(service.events, record)
		return virtualCapabilityChangeSuccess(toolName, "calendar", "created", []string{record.ID}, record.Values)
	case "event_list":
		events, errorValue := virtualCalendarEventList(service.events, input)
		if errorValue != nil {
			return virtualCapabilityInvalidInput(toolName, errorValue.Error())
		}
		result := map[string]any{"events": events}
		if virtualCatalogResultDeclares(toolName, "totalCount") {
			result["totalCount"] = len(events)
		}
		return virtualCapabilitySuccess(toolName, result)
	case "event_update":
		if len(input) < 2 {
			return virtualCapabilityInvalidInput(toolName, "at least one calendar event field must be updated")
		}
		index := virtualCapabilityRecordIndexByHint(service.events, input, "eventHint", "title")
		if index < 0 {
			return virtualCapabilityNotFound(toolName, "calendar event")
		}
		mergeVirtualCalendarEvent(service.events[index].Values, input, requester, false)
		service.events[index].Values["updatedAt"] = service.nextVirtualCalendarUpdatedAt()
		return virtualCapabilityChangeSuccess(toolName, "calendar", "updated", []string{service.events[index].ID}, service.events[index].Values)
	default:
		if virtualCapabilityRequestNeedsApproval(requestBody) {
			return virtualCapabilityApprovalRequired(toolName)
		}
		index := virtualCapabilityRecordIndexByHint(service.events, input, "eventHint", "title")
		if index < 0 {
			return virtualCapabilityNotFound(toolName, "calendar event")
		}
		deletedRecord := service.events[index]
		service.events = append(service.events[:index], service.events[index+1:]...)
		result := map[string]any{"eventID": deletedRecord.ID, "deleted": true}
		return virtualCapabilityChangeSuccess(toolName, "calendar", "deleted", []string{deletedRecord.ID}, result)
	}
}

func (service *virtualCapabilityService) scheduleResponse(toolName string, requestBody []byte) string {
	input := virtualCapabilityInput(requestBody)
	switch toolName {
	case "schedule_create":
		scheduleID := fmt.Sprintf("virtual-schedule-%03d", len(service.schedules)+1)
		record := virtualCapabilityRecord{ID: scheduleID, Values: service.virtualScheduleValues(scheduleID, input, requestBody)}
		service.schedules = append(service.schedules, record)
		return virtualCapabilityChangeSuccess(toolName, "schedule", "created", []string{record.ID}, record.Values)
	case "schedule_list":
		result := map[string]any{"schedules": virtualScheduleListValues(service.schedules)}
		if virtualCatalogResultDeclares(toolName, "totalCount") {
			result["totalCount"] = len(service.schedules)
		}
		return virtualCapabilitySuccess(toolName, result)
	case "schedule_update":
		index := virtualCapabilityRecordIndexByHint(service.schedules, input, "scheduleHint", "description")
		if index < 0 {
			return virtualCapabilityNotFound(toolName, "schedule")
		}
		mergeVirtualSchedule(service.schedules[index].Values, input)
		service.schedules[index].Values["nextRunAt"] = service.nextVirtualScheduleRunAt()
		return virtualCapabilityChangeSuccess(toolName, "schedule", "updated", []string{service.schedules[index].ID}, service.schedules[index].Values)
	default:
		cancelledSchedules := []map[string]any{}
		cancelledScheduleIDs := []string{}
		effects := []map[string]any{}
		for _, scheduleHint := range stringSliceValue(input["scheduleHints"]) {
			index := virtualCapabilityRecordIndexByHint(service.schedules, map[string]any{"scheduleHint": scheduleHint}, "scheduleHint", "description")
			if index < 0 {
				return virtualCapabilityNotFound(toolName, "schedule")
			}
			cancelledSchedule := service.schedules[index]
			service.schedules = append(service.schedules[:index], service.schedules[index+1:]...)
			cancelledSchedules = append(cancelledSchedules, map[string]any{
				"scheduleID":  cancelledSchedule.ID,
				"description": stringValue(cancelledSchedule.Values["description"]),
			})
			cancelledScheduleIDs = append(cancelledScheduleIDs, cancelledSchedule.ID)
			effects = append(effects, map[string]any{"objectType": "schedule", "effect": "deleted", "id": cancelledSchedule.ID})
		}
		return virtualCapabilityJSON(map[string]any{
			"provider":        "virtual",
			"selectedBackend": "device",
			"toolName":        toolName,
			"outcome":         "succeeded",
			"status":          "ok",
			"result":          map[string]any{"scheduleIDs": cancelledScheduleIDs, "cancelled": cancelledSchedules},
			"effects":         effects,
		})
	}
}

func (service *virtualCapabilityService) virtualScheduleValues(scheduleID string, input map[string]any, requestBody []byte) map[string]any {
	conversation := virtualCapabilityConversationFromRequest(requestBody)
	values := map[string]any{
		"scheduleID":       scheduleID,
		"description":      "",
		"taskInstruction":  "",
		"timeZone":         "Asia/Seoul",
		"kind":             "once",
		"nextRunAt":        service.nextVirtualScheduleRunAt(),
		"conversationID":   conversation.conversationID,
		"replyTargetID":    conversation.replyTargetID,
		"agentProfileName": "default",
	}
	mergeVirtualSchedule(values, input)
	if strings.TrimSpace(stringValue(values["description"])) == "" {
		values["description"] = stringValue(values["taskInstruction"])
	}
	return values
}

func (service *virtualCapabilityService) nextVirtualScheduleRunAt() string {
	service.scheduleRevision++
	return time.Date(2027, time.January, 1, 0, 0, service.scheduleRevision, 0, time.UTC).Format(time.RFC3339)
}

func mergeVirtualSchedule(schedule map[string]any, input map[string]any) {
	for _, fieldName := range []string{"description", "taskInstruction", "timeZone", "kind", "runAt", "expiresAt", "intervalSecond", "cronExpression", "maxRunCount"} {
		if value, isPresent := input[fieldName]; isPresent {
			schedule[fieldName] = value
		}
	}
}

func virtualScheduleListValues(records []virtualCapabilityRecord) []map[string]any {
	schedules := []map[string]any{}
	for _, record := range records {
		schedules = append(schedules, map[string]any{
			"scheduleID":      record.ID,
			"taskInstruction": stringValue(record.Values["taskInstruction"]),
			"description":     stringValue(record.Values["description"]),
			"cadence":         stringValue(record.Values["kind"]),
			"status":          "active",
			"nextRunAt":       stringValue(record.Values["nextRunAt"]),
		})
	}
	return schedules
}

type virtualCapabilityConversation struct {
	conversationID string
	replyTargetID  string
}

func virtualCapabilityConversationFromRequest(requestBody []byte) virtualCapabilityConversation {
	var requestDocument struct {
		Context struct {
			ConversationID string `json:"conversationID"`
			ReplyTargetID  string `json:"replyTargetID"`
		} `json:"context"`
	}
	_ = json.Unmarshal(requestBody, &requestDocument)
	return virtualCapabilityConversation{
		conversationID: strings.TrimSpace(requestDocument.Context.ConversationID),
		replyTargetID:  strings.TrimSpace(requestDocument.Context.ReplyTargetID),
	}
}

func (service *virtualCapabilityService) virtualCalendarEventValues(eventID string, input map[string]any, requester virtualCapabilityRequester) map[string]any {
	values := map[string]any{
		"eventID":      eventID,
		"title":        "",
		"note":         "",
		"location":     "",
		"startsAt":     "",
		"endsAt":       "",
		"isWholeDay":   false,
		"participants": []any{},
		"updatedAt":    service.nextVirtualCalendarUpdatedAt(),
	}
	mergeVirtualCalendarEvent(values, input, requester, true)
	return values
}

func (service *virtualCapabilityService) nextVirtualCalendarUpdatedAt() string {
	service.calendarRevision++
	return time.Date(2026, time.January, 1, 0, 0, service.calendarRevision, 0, time.UTC).Format(time.RFC3339)
}

func mergeVirtualCalendarEvent(event map[string]any, input map[string]any, requester virtualCapabilityRequester, includeRequesterDefault bool) {
	for _, fieldName := range []string{"title", "note", "location", "startsAt", "endsAt", "isWholeDay", "notifyMinutesBefore"} {
		if value, isPresent := input[fieldName]; isPresent {
			event[fieldName] = value
		}
	}
	if participantHints, hasParticipants := input["participantPersonHints"]; hasParticipants {
		event["participants"] = virtualCalendarParticipants(participantHints, requester, virtualCalendarIncludesRequester(input, includeRequesterDefault))
		return
	}
	if virtualCalendarIncludesRequester(input, includeRequesterDefault) {
		event["participants"] = appendVirtualCalendarRequester(event["participants"], requester)
	}
}

func virtualCalendarEventList(records []virtualCapabilityRecord, input map[string]any) ([]map[string]any, error) {
	query := strings.ToLower(strings.TrimSpace(stringValue(input["query"])))
	start, end, errorValue := virtualCalendarWindow(input)
	if errorValue != nil {
		return nil, errorValue
	}
	limit, errorValue := virtualCalendarLimit(input)
	if errorValue != nil {
		return nil, errorValue
	}
	events := make([]map[string]any, 0, len(records))
	for _, record := range records {
		if query != "" && !virtualCalendarEventMatches(record.Values, query) {
			continue
		}
		if !virtualCalendarEventOverlapsWindow(record.Values, start, end) {
			continue
		}
		events = append(events, listedVirtualCalendarEvent(record.Values))
		if limit > 0 && float64(len(events)) >= limit {
			break
		}
	}
	return events, nil
}

func listedVirtualCalendarEvent(event map[string]any) map[string]any {
	listed := maps.Clone(event)
	listed["source"] = "event"
	listed["readOnly"] = false
	return listed
}

func virtualCalendarEventMatches(event map[string]any, query string) bool {
	searchText := strings.ToLower(strings.Join([]string{
		stringValue(event["title"]),
		stringValue(event["note"]),
		stringValue(event["location"]),
	}, "\n"))
	return strings.Contains(searchText, query)
}

func virtualCalendarWindow(input map[string]any) (*time.Time, *time.Time, error) {
	startValue := strings.TrimSpace(stringValue(input["startsAt"]))
	endValue := strings.TrimSpace(stringValue(input["endsAt"]))
	if startValue == "" && endValue == "" {
		return nil, nil, nil
	}
	if startValue == "" || endValue == "" {
		return nil, nil, errors.New("startsAt and endsAt must be provided together")
	}
	start, errorValue := parseVirtualCalendarTime(startValue)
	if errorValue != nil {
		return nil, nil, fmt.Errorf("startsAt is invalid: %w", errorValue)
	}
	end, errorValue := parseVirtualCalendarTime(endValue)
	if errorValue != nil {
		return nil, nil, fmt.Errorf("endsAt is invalid: %w", errorValue)
	}
	if !end.After(start) {
		return nil, nil, errors.New("endsAt must be after startsAt")
	}
	return &start, &end, nil
}

func virtualCalendarLimit(input map[string]any) (float64, error) {
	value, isPresent := input["limit"]
	if !isPresent {
		return 0, nil
	}
	number, isNumber := value.(float64)
	if !isNumber || number <= 0 || math.Trunc(number) != number {
		return 0, errors.New("limit must be a positive whole number")
	}
	return number, nil
}

func virtualCalendarEventOverlapsWindow(event map[string]any, start *time.Time, end *time.Time) bool {
	if start == nil || end == nil {
		return true
	}
	eventStart, startError := parseVirtualCalendarTime(stringValue(event["startsAt"]))
	eventEnd, endError := parseVirtualCalendarTime(stringValue(event["endsAt"]))
	if startError != nil || endError != nil {
		return false
	}
	return eventStart.Before(*end) && eventEnd.After(*start)
}

func parseVirtualCalendarTime(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if parsedTime, errorValue := time.Parse(layout, strings.TrimSpace(value)); errorValue == nil {
			return parsedTime, nil
		}
	}
	return time.Time{}, errors.New("expected RFC3339 timestamp or YYYY-MM-DD date")
}

type virtualCapabilityRequester struct {
	PersonID string
	Name     string
	Email    string
}

func virtualCapabilityRequesterFromRequest(requestBody []byte) virtualCapabilityRequester {
	var requestDocument struct {
		Context struct {
			RequesterPersonID string `json:"requesterPersonID"`
			RequesterName     string `json:"requesterName"`
			RequesterEmail    string `json:"requesterEmail"`
		} `json:"context"`
	}
	_ = json.Unmarshal(requestBody, &requestDocument)
	return virtualCapabilityRequester{
		PersonID: strings.TrimSpace(requestDocument.Context.RequesterPersonID),
		Name:     strings.TrimSpace(requestDocument.Context.RequesterName),
		Email:    strings.ToLower(strings.TrimSpace(requestDocument.Context.RequesterEmail)),
	}
}

func virtualCalendarIncludesRequester(input map[string]any, defaultValue bool) bool {
	value, isPresent := input["includeRequester"]
	if !isPresent {
		return defaultValue
	}
	includeRequester, isBoolean := value.(bool)
	return isBoolean && includeRequester
}

func virtualCalendarParticipants(people any, requester virtualCapabilityRequester, includeRequester bool) []any {
	participants := []any{}
	for _, person := range stringSliceValue(people) {
		participants = appendVirtualCalendarParticipant(participants, virtualCapabilityRequester{Name: person})
	}
	if includeRequester {
		participants = appendVirtualCalendarParticipant(participants, requester)
	}
	return participants
}

func appendVirtualCalendarRequester(participants any, requester virtualCapabilityRequester) []any {
	result, _ := participants.([]any)
	return appendVirtualCalendarParticipant(result, requester)
}

func appendVirtualCalendarParticipant(participants []any, requester virtualCapabilityRequester) []any {
	name := firstNonEmptyVirtualValue(requester.Name, requester.Email, requester.PersonID)
	if name == "" {
		return participants
	}
	for _, participant := range participants {
		document, _ := participant.(map[string]any)
		if strings.EqualFold(stringValue(document["name"]), name) {
			return participants
		}
	}
	return append(participants, map[string]any{
		"personID": requester.PersonID,
		"name":     name,
		"email":    requester.Email,
	})
}

func firstNonEmptyVirtualValue(values ...string) string {
	for _, value := range values {
		if trimmedValue := strings.TrimSpace(value); trimmedValue != "" {
			return trimmedValue
		}
	}
	return ""
}

func stringSliceValue(value any) []string {
	values, _ := value.([]any)
	result := make([]string, 0, len(values))
	for _, entry := range values {
		if normalizedValue := strings.TrimSpace(stringValue(entry)); normalizedValue != "" {
			result = append(result, normalizedValue)
		}
	}
	return result
}

func virtualCapabilityInput(requestBody []byte) map[string]any {
	var requestDocument struct {
		Input map[string]any `json:"input"`
	}
	if json.Unmarshal(requestBody, &requestDocument) != nil || requestDocument.Input == nil {
		return map[string]any{}
	}
	return requestDocument.Input
}

func virtualCapabilityRecordIndexByID(records []virtualCapabilityRecord, input map[string]any, idFieldName string) int {
	requestedID := strings.TrimSpace(stringValue(input[idFieldName]))
	for index, record := range records {
		if record.ID == requestedID {
			return index
		}
	}
	return -1
}

func virtualCapabilityRecordIndexByHint(records []virtualCapabilityRecord, input map[string]any, hintFieldName string, titleFieldName string) int {
	hint := strings.TrimSpace(stringValue(input[hintFieldName]))
	if hint == "" {
		return -1
	}
	for index, record := range records {
		if record.ID == hint {
			return index
		}
	}
	matchingIndex := -1
	matchCount := 0
	for index, record := range records {
		if stringValue(record.Values[titleFieldName]) == hint {
			matchingIndex = index
			matchCount++
		}
	}
	if matchCount == 1 {
		return matchingIndex
	}
	return -1
}

func mergeVirtualCapabilityRecord(record map[string]any, input map[string]any, excludedFieldNames ...string) {
	excludedFields := map[string]bool{}
	for _, fieldName := range excludedFieldNames {
		excludedFields[fieldName] = true
	}
	for fieldName, value := range input {
		if !excludedFields[fieldName] {
			record[fieldName] = value
		}
	}
}

func virtualCapabilityRecordValues(records []virtualCapabilityRecord) []map[string]any {
	values := make([]map[string]any, 0, len(records))
	for _, record := range records {
		values = append(values, record.Values)
	}
	return values
}

func virtualCapabilitySuccess(toolName string, result any) string {
	return virtualCapabilityChangeSuccess(toolName, "", "", nil, result)
}

// internkim's capabilityd authors text beside the result for these two only
// (internal/capabilityd/file_read_tool.go); every other tool answers with the
// result alone, which the runtime then shows the model.
func virtualCapabilityReadSuccess(toolName string, text string, result any) string {
	return virtualCapabilityJSON(map[string]any{"provider": "virtual", "selectedBackend": "device", "toolName": toolName, "outcome": "succeeded", "status": "ok", "content": text, "result": result})
}

func virtualCapabilityChangeSuccess(toolName string, objectType string, effect string, ids []string, result any) string {
	effects := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		effects = append(effects, map[string]any{"objectType": objectType, "effect": effect, "id": id})
	}
	return virtualCapabilityJSON(map[string]any{
		"provider":        "virtual",
		"selectedBackend": "device",
		"toolName":        toolName,
		"outcome":         "succeeded",
		"status":          "ok",
		"result":          result,
		"effects":         effects,
	})
}

func virtualCapabilityApprovalRequired(toolName string) string {
	result := map[string]any{"errorCode": "approval_required", "failureStage": "authorization", "message": "requires approval"}
	return virtualCapabilityJSON(map[string]any{"provider": "virtual", "selectedBackend": "device", "toolName": toolName, "outcome": "denied", "status": "denied", "content": "requires approval", "message": "requires approval", "errorCode": "approval_required", "failureStage": "authorization", "result": result})
}

func virtualCapabilityUnreachable(toolName string) string {
	message := "the record could not be reached"
	return virtualCapabilityJSON(map[string]any{
		"provider":        "virtual",
		"selectedBackend": "device",
		"toolName":        toolName,
		"outcome":         "failed",
		"status":          "error",
		"isError":         true,
		"content":         message,
		"message":         message,
		"errorCode":       "record_unreachable",
		"failureStage":    "execution",
		"result":          map[string]any{"error": message, "retryable": false, "safeRetry": false},
	})
}

func virtualCapabilityInvalidInput(toolName string, message string) string {
	return virtualCapabilityJSON(map[string]any{
		"provider":        "virtual",
		"selectedBackend": "device",
		"toolName":        toolName,
		"outcome":         "failed",
		"status":          "error",
		"content":         message,
		"message":         message,
		"errorCode":       "invalid_input",
		"failureStage":    "input",
		"result":          map[string]any{"message": message},
	})
}

func virtualCapabilityNotFound(toolName string, resourceName string) string {
	message := "virtual " + resourceName + " not found"
	return virtualCapabilityJSON(map[string]any{"provider": "virtual", "selectedBackend": "device", "toolName": toolName, "outcome": "failed", "status": "error", "content": message, "message": message, "errorCode": "not_found", "failureStage": "lookup", "result": map[string]any{"message": message}})
}

func virtualCapabilityJSON(document any) string {
	encodedDocument, errorValue := json.Marshal(document)
	if errorValue != nil {
		return `{"provider":"virtual","status":"error","message":"virtual response encoding failed"}`
	}
	return string(encodedDocument)
}

func stringValue(value any) string {
	text, isString := value.(string)
	if !isString {
		return ""
	}
	return text
}

func jsonObjectOrEmpty(document []byte) string {
	trimmedDocument := strings.TrimSpace(string(document))
	if trimmedDocument == "" {
		return "{}"
	}
	var decodedDocument map[string]any
	if errorValue := json.Unmarshal([]byte(trimmedDocument), &decodedDocument); errorValue != nil {
		return "{}"
	}
	return trimmedDocument
}

func virtualCapabilityRequestNeedsApproval(requestBody []byte) bool {
	var requestDocument struct {
		Context struct {
			HoldID string `json:"holdID"`
		} `json:"context"`
	}
	if len(requestBody) == 0 || json.Unmarshal(requestBody, &requestDocument) != nil {
		return true
	}
	return strings.TrimSpace(requestDocument.Context.HoldID) == ""
}

func streamProgressObserver(writer io.Writer) func(task.RawTurnEvent) {
	return func(rawTurnEvent task.RawTurnEvent) {
		switch {
		case rawTurnEvent.Name == agentcontract.TaskEventAgentCheckpointSent:
			fmt.Fprintf(writer, "  ↳ reply: %s\n", checkpointReplyMessage(rawTurnEvent.Body))
		case strings.HasPrefix(rawTurnEvent.Name, agentcontract.ToolTaskEventPrefix) && strings.HasSuffix(rawTurnEvent.Name, agentcontract.ToolTaskEventRequestedSuffix):
			fmt.Fprintf(writer, "  ↳ tool: %s\n", strings.TrimSuffix(strings.TrimPrefix(rawTurnEvent.Name, agentcontract.ToolTaskEventPrefix), agentcontract.ToolTaskEventRequestedSuffix))
		}
	}
}

func (harness *VirtualSessionHarness) Run(ctx context.Context) (VirtualSessionResult, error) {
	defer harness.Close()
	return harness.RunTurns(ctx)
}

func (harness *VirtualSessionHarness) Close() {
	if harness.cleanup != nil {
		harness.cleanup()
	}
}

func (harness *VirtualSessionHarness) RunTurns(ctx context.Context) (VirtualSessionResult, error) {
	if harness.scenario.ProgressWriter != nil {
		unregisterProgress := harness.taskEventService.RegisterTurnObserver(streamProgressObserver(harness.scenario.ProgressWriter))
		defer unregisterProgress()
	}
	result := VirtualSessionResult{
		ScenarioName:          harness.scenario.Name,
		ArtifactDirectoryPath: harness.artifactPath,
	}
	digestsBefore, errorValue := workspaceFileDigests(harness.workspacePath)
	if errorValue != nil {
		return result, errorValue
	}
	messageIndex := 0
	for index, virtualTurn := range harness.scenario.Turns {
		if harness.scriptedModel != nil {
			for range scenarioTurnRouterCalls(harness.scenario, virtualTurn) {
				harness.scriptedModel.EnqueueStructuredResponses("bluecollar_turn_router", scenarioTurnWordsResponse())
			}
			harness.turnScript.beginTurn(index+1, scenarioTurnScriptEntries(harness.scenario, virtualTurn))
			harness.scriptedModel.SetActionResponses(materializeScriptedWorkspacePaths(harness.workspacePath, virtualTurn.ActionResponses)...)
			harness.scriptedModel.UseActionServedObserver(harness.steerAfterFirstAction(virtualTurn.SteerAfterFirstAction))
			harness.changeChecks.beginTurn(index+1, virtualTurn.ChangeCheckAnswers)
			if len(virtualTurn.ExpectedChangesResponses) > 0 {
				harness.scriptedModel.EnqueueStructuredResponses("bluecollar_expected_changes", virtualTurn.ExpectedChangesResponses...)
			}
		}
		turnResults, errorValue := harness.runTurnBurst(ctx, messageIndex, virtualTurn)
		messageIndex += 1 + len(virtualTurn.BeforeReplyMessages)
		if errorValue != nil {
			result.TurnResults = append(result.TurnResults, turnResults...)
			return result, errorValue
		}
		for resultIndex, turnResult := range turnResults {
			turnResult.InformationalAssertions = informationalAssertionResults(virtualTurn, turnResult)
			result.TurnResults = append(result.TurnResults, turnResult)
			if resultIndex == len(turnResults)-1 {
				if errorValue := harness.assertTurnResult(virtualTurn, turnResult); errorValue != nil {
					return result, fmt.Errorf("%s turn %d: %w", harness.scenario.Name, index+1, errorValue)
				}
			}
		}
		finalTurnResult := turnResults[len(turnResults)-1]
		if harness.scriptedModel != nil {
			if errorValue := assertScriptedControlCallsServed(finalTurnResult.LanguageModelCallEvents); errorValue != nil {
				return result, fmt.Errorf("%s turn %d: %w", harness.scenario.Name, index+1, errorValue)
			}
			if errorValue := assertNoScriptedResponseResidue(harness.scriptedModel, harness.turnScript, harness.changeChecks); errorValue != nil {
				return result, fmt.Errorf("%s turn %d: %w; events: %s", harness.scenario.Name, index+1, errorValue, summarizeEvents(finalTurnResult.Events))
			}
		}
		for promptIndex, prompt := range append([]string{virtualTurn.Prompt}, virtualTurn.BeforeReplyMessages...) {
			messageTurn := virtualTurn
			messageTurn.Prompt = prompt
			harness.rememberTurn(messageTurn, turnResults[promptIndex])
		}
	}
	if errorValue := harness.assertWorkspaceFootprint(digestsBefore); errorValue != nil {
		return result, errorValue
	}
	return result, nil
}

func (harness *VirtualSessionHarness) assertWorkspaceFootprint(digestsBefore map[string]string) error {
	digestsAfter, errorValue := workspaceFileDigests(harness.workspacePath)
	if errorValue != nil {
		return errorValue
	}
	changes := changedFilesOutsideWritableScope(digestsBefore, digestsAfter, harness.scenario.WritableWorkspacePaths)
	if len(changes) == 0 {
		return nil
	}
	return fmt.Errorf("%s changed files it never claimed: %s. A scenario asserts what the agent produced and nothing asserted what it left behind, so declare these in WritableWorkspacePaths or find out who wrote them", harness.scenario.Name, strings.Join(changes, "; "))
}

func (harness *VirtualSessionHarness) runTurnBurst(ctx context.Context, index int, virtualTurn VirtualTurn) ([]VirtualTurnResult, error) {
	burstContext, cancel := context.WithCancel(ctx)
	var runningTurns sync.WaitGroup
	defer func() {
		cancel()
		runningTurns.Wait()
	}()
	initialReplyCount := harness.adapter.ReplyCount()
	prompts := append([]string{virtualTurn.Prompt}, virtualTurn.BeforeReplyMessages...)
	if len(prompts) == 1 {
		turnResult, errorValue := harness.runTurn(ctx, index, virtualTurn)
		return []VirtualTurnResult{turnResult}, errorValue
	}
	results := make([]VirtualTurnResult, 0, len(prompts))
	var previousResult <-chan virtualTurnResult
	for promptIndex, prompt := range prompts {
		isFinal := promptIndex == len(prompts)-1
		harness.adapter.prepareProgressBarrier(!isFinal)
		turn := virtualTurn
		turn.Prompt = prompt
		turn.BeforeReplyMessages = nil
		currentResult := make(chan virtualTurnResult, 1)
		runningTurns.Add(1)
		go func(turnIndex int, currentTurn VirtualTurn) {
			defer runningTurns.Done()
			turnResult, errorValue := harness.runTurn(burstContext, turnIndex, currentTurn)
			currentResult <- virtualTurnResult{result: turnResult, errorValue: errorValue}
		}(index+promptIndex, turn)
		if !isFinal {
			select {
			case <-harness.adapter.progressArrivedChannel():
			case completed := <-currentResult:
				return append(results, completed.result), fmt.Errorf("burst message ended before its progress barrier: %w", completed.errorValue)
			case <-ctx.Done():
				cancel()
				return results, ctx.Err()
			}
		}
		if previousResult != nil {
			var completed virtualTurnResult
			select {
			case completed = <-previousResult:
			case <-ctx.Done():
				cancel()
				return results, ctx.Err()
			}
			if completed.errorValue != nil {
				return results, completed.errorValue
			}
			results = append(results, completed.result)
		}
		previousResult = currentResult
	}
	var completed virtualTurnResult
	select {
	case completed = <-previousResult:
	case <-ctx.Done():
		cancel()
		return results, ctx.Err()
	}
	if completed.errorValue != nil {
		return results, completed.errorValue
	}
	results = append(results, completed.result)
	if replyCount := harness.adapter.ReplyCount() - initialReplyCount; replyCount != 1 {
		return results, fmt.Errorf("burst produced %d replies, expected one", replyCount)
	}
	return results, nil
}

type virtualTurnResult struct {
	result     VirtualTurnResult
	errorValue error
}

func actionScriptedLanguageModelForScenario(scenario VirtualSessionScenario) *agenttest.ScriptedLanguageModel {
	if scenario.DisableScriptedModel {
		return nil
	}
	if !scenarioNeedsScriptedModel(scenario) {
		return nil
	}
	return agenttest.NewScriptedLanguageModel(agenttest.ScriptedLanguageModelOptions{
		ProviderName:             "virtual",
		ModelName:                "scripted",
		DefaultResponsesBySchema: scenarioDefaultResponses(scenario),
	})
}

func scenarioNeedsScriptedModel(scenario VirtualSessionScenario) bool {
	if strings.TrimSpace(scenario.AddressingResponse) != "" {
		return true
	}
	for _, virtualTurn := range scenario.Turns {
		if len(virtualTurn.ActionResponses) > 0 {
			return true
		}
	}
	return false
}

func scenarioDefaultResponses(scenario VirtualSessionScenario) map[string]string {
	defaultResponses := map[string]string{"bluecollar_expected_changes": `{"expectedChanges":[]}`}
	if virtualEvidenceRequiresExternalSend(scenario.RouterRequiredEvidence) {
		defaultResponses["bluecollar_execution_plan"] = `{"originalInstruction":"scripted external send","summary":"scripted external send","targets":[],"schedule":"","startAt":"","endAt":"","cadence":"","externalSend":true,"thirdPartyExternalSend":true,"repeated":false,"highFrequency":false,"destructive":false,"permissionChange":false,"publicDeploy":false,"paidAction":false,"missingInformation":[],"continuationInstruction":"scripted external send"}`
	}
	if scenario.ScriptedExecutionPlan != nil {
		if document, errorValue := json.Marshal(scenario.ScriptedExecutionPlan); errorValue == nil {
			defaultResponses["bluecollar_execution_plan"] = string(document)
		}
	}
	return defaultResponses
}

func scenarioTurnScriptFor(scriptedModel *agenttest.ScriptedLanguageModel) *scenarioTurnScript {
	if scriptedModel == nil {
		return nil
	}
	return &scenarioTurnScript{}
}

func scenarioRouterResponsesForTurn(scenario VirtualSessionScenario, virtualTurn VirtualTurn) []string {
	if !virtualTurnReachesRouter(virtualTurn) {
		return nil
	}
	if strings.TrimSpace(virtualTurn.RouterApproval) != "" {
		return []string{scenarioApprovalRouterResponse(virtualTurn.RouterApproval)}
	}
	if strings.TrimSpace(virtualTurn.RouterChoice) != "" {
		return []string{scenarioChoiceRouterResponse(virtualTurn.RouterChoice)}
	}
	return []string{scenarioTurnRouterResponse(scenario, virtualTurn)}
}

func scenarioTurnRouterCalls(scenario VirtualSessionScenario, virtualTurn VirtualTurn) []string {
	if strings.TrimSpace(virtualTurn.RouterApproval) != "" || virtualTurn.AnswersApprovalHold || virtualTurn.ReadsNoIntakeDecision {
		return nil
	}
	calls := []string{}
	for _, response := range scenarioRouterResponsesForTurn(scenario, virtualTurn) {
		if routerWritesWordsAfter(response) {
			calls = append(calls, response)
		}
	}
	return calls
}

func routerWritesWordsAfter(routerResponse string) bool {
	var decision turnclassification.TurnDecision
	if errorValue := json.Unmarshal([]byte(routerResponse), &decision); errorValue != nil {
		return false
	}
	return decision.EndsInTheRoutersWords()
}

func scenarioTurnScriptEntries(scenario VirtualSessionScenario, virtualTurn VirtualTurn) []string {
	if virtualTurn.ReadsNoIntakeDecision {
		return nil
	}
	return scenarioRouterResponsesForTurn(scenario, virtualTurn)
}

func scenarioTurnWordsResponse() string {
	return `{"reason":"scripted scenario default","userFacingReply":"","clarificationQuestion":"","clarificationOptions":[],"busyInstruction":"","expectedResults":[]}`
}

func virtualTurnReachesRouter(virtualTurn VirtualTurn) bool {
	switch normalizedResponseExpectation(virtualTurn.ExpectedResponse) {
	case VirtualResponseIgnore, VirtualResponseIgnoreOrReact, VirtualResponseReact:
		return false
	}
	return true
}

func assertScriptedControlCallsServed(callEvents []VirtualLanguageModelCallEvent) error {
	for _, event := range callEvents {
		if !event.IsError || event.WasCorrected {
			continue
		}
		switch event.SchemaName {
		case "bluecollar_turn_router", "bluecollar_expected_changes", "bluecollar_change_check":
			return fmt.Errorf("scripted %s call failed without an enqueued response: %s", event.SchemaName, event.Error)
		}
	}
	return nil
}

func assertNoScriptedResponseResidue(scriptedModel *agenttest.ScriptedLanguageModel, turnScript *scenarioTurnScript, changeChecks *scenarioChangeChecks) error {
	if turnScript != nil && turnScript.pendingCount() > 0 {
		return fmt.Errorf("scripted turns were left undecided after the turn: %d", turnScript.pendingCount())
	}
	if changeChecks.pendingCount() > 0 {
		return fmt.Errorf("scripted change checks were left unasked after the turn: %d", changeChecks.pendingCount())
	}
	pendingCounts := scriptedModel.PendingResponseCounts()
	if len(pendingCounts) == 0 {
		return nil
	}
	return fmt.Errorf("scripted responses were left unconsumed after the turn: %v", pendingCounts)
}

func virtualEvidenceRequiresExternalSend(requiredEvidence []string) bool {
	for _, toolName := range requiredEvidence {
		switch strings.TrimSpace(toolName) {
		case "message_send", "mail_message_send", "slack.message.send":
			return true
		}
	}
	return false
}

func scenarioChoiceRouterResponse(choiceKey string) string {
	document, errorValue := json.Marshal(map[string]any{
		"route":            "continue_task",
		"classification":   "bounded_task",
		"taskShape":        "maintenance_task",
		"level":            "low",
		"choices":          []string{strings.TrimSpace(choiceKey)},
		"responseLanguage": "ko",
		"reason":           "scripted choice reply classification",
		"userFacingReply":  "",
	})
	if errorValue != nil {
		return "{}"
	}
	return string(document)
}

func scenarioApprovalRouterResponse(approval string) string {
	routerDocument := map[string]any{
		"route":            "continue_task",
		"classification":   "bounded_task",
		"taskShape":        "maintenance_task",
		"level":            "low",
		"approval":         strings.TrimSpace(approval),
		"responseLanguage": "ko",
		"reason":           "scripted approval reply classification",
		"userFacingReply":  "",
	}
	document, errorValue := json.Marshal(routerDocument)
	if errorValue != nil {
		return "{}"
	}
	return string(document)
}

func scenarioTurnRouterResponse(scenario VirtualSessionScenario, virtualTurn VirtualTurn) string {
	taskLevel := agentcontract.NormalizeTaskLevel(scenario.RouterTaskLevel)
	if taskLevel == "" {
		taskLevel = agentcontract.TaskLevelLow
	}
	requiredEvidence := scenario.RouterRequiredEvidence
	if len(virtualTurn.RouterRequiredEvidence) > 0 {
		requiredEvidence = virtualTurn.RouterRequiredEvidence
	}
	taskShape := scenario.RouterTaskShape
	if virtualTurn.RouterTaskShape != "" {
		taskShape = virtualTurn.RouterTaskShape
	}
	if taskShape == "" {
		taskShape = agentcontract.TaskShapeMaintenanceTask
	}
	classification := "bounded_task"
	if taskShape == agentcontract.TaskShapeImmediateReply {
		classification = "quick_reply"
	}
	route := "start_task"
	if virtualTurnExpectsEvent(virtualTurn, agentcontract.TaskEventAskResolved) {
		route = "continue_task"
	}
	routerDocument := map[string]any{
		"route":                  route,
		"classification":         classification,
		"taskShape":              taskShape,
		"level":                  string(taskLevel),
		"requestedOutputFormats": nil,
		"expectedResults":        []any{},
		"responseLanguage":       "ko",
		"reason":                 "scripted scenario default",
		"userFacingReply":        "",
		"initialToolNames":       appendUniqueScenarioToolNames(scenario.InitialToolNames, requiredEvidence),
		"initialSkillNames":      scenario.RouterSkillNames,
		"priorTaskReference":     "none",
	}
	if virtualTurnExpectsEvent(virtualTurn, agentcontract.TaskEventConfirmationReplyClassified) {
		routerDocument["approval"] = "approve"
	}
	encodedDocument, errorValue := json.Marshal(routerDocument)
	if errorValue != nil {
		return `{"route":"start_task","classification":"bounded_task","taskShape":"maintenance_task","level":"low","requestedOutputFormats":null,"expectedResults":[],"requiredEvidence":[],"responseLanguage":"ko","reason":"scripted scenario default","userFacingReply":"","initialToolNames":[],"priorTaskReference":"none"}`
	}
	return string(encodedDocument)
}

func appendUniqueScenarioToolNames(toolNames []string, additionalToolNames []string) []string {
	merged := append([]string{}, toolNames...)
	seen := map[string]bool{}
	for _, toolName := range merged {
		seen[toolName] = true
	}
	for _, toolName := range additionalToolNames {
		if toolName == "" || seen[toolName] {
			continue
		}
		seen[toolName] = true
		merged = append(merged, toolName)
	}
	return merged
}

func virtualTurnExpectsEvent(virtualTurn VirtualTurn, eventName string) bool {
	for _, expectedEventName := range virtualTurn.ExpectedEvents {
		if expectedEventName == eventName {
			return true
		}
	}
	return false
}

func (harness *VirtualSessionHarness) runTurn(ctx context.Context, index int, virtualTurn VirtualTurn) (VirtualTurnResult, error) {
	if virtualTurn.FiresDueApprovedSchedules {
		return harness.fireDueApprovedSchedules(ctx)
	}
	reactionStartIndex := harness.adapter.ReactionCount()
	modelRequestStartIndex := 0
	if harness.requestRecorder != nil {
		modelRequestStartIndex = harness.requestRecorder.RequestCount()
	}
	modelCallStartIndex := 0
	if harness.callRecorder != nil {
		modelCallStartIndex = harness.callRecorder.CallCount()
	}
	messages := harness.adapter.VisibleHistory()
	messages = append(messages, virtualTurn.ContextMessages...)
	conversationID := virtualConversationID
	if virtualTurn.RepliesInDirectMessage {
		conversationID = virtualDirectConversationID
	}
	historyCursor := ""
	if len(messages) > 0 {
		historyCursor = conversationID
	}
	inputAttachments, errorValue := harness.adapter.receiveMessageAttachments(virtualMessageID(index), virtualTurn.InputAttachments)
	if errorValue != nil {
		return VirtualTurnResult{}, errorValue
	}
	event := connectors.PlatformInboundEvent{
		Platform:       "virtual",
		Source:         "e2e",
		ConversationID: conversationID,
		MessageID:      virtualMessageID(index),
		IsThread:       virtualTurn.IsThread,
		SenderID:       "user-1",
		ReplyTargetID:  virtualReplyTargetID(index, virtualTurn),
		Prompt:         virtualTurn.Prompt,
		Context: connectors.VisibleContext{
			Messages:         messages,
			HasMoreBefore:    len(messages) > 0,
			HistoryCursor:    historyCursor,
			InputAttachments: inputAttachments,
			Materials: append([]connectors.InputAttachment{},
				virtualTurn.ContextMaterials...,
			),
			Sender: connectors.VisibleContextSender{
				Platform:    "virtual",
				SenderID:    "user-1",
				Handle:      "sample",
				Email:       "sample@example.com",
				Name:        "샘플",
				CallingName: "샘플 님",
			},
			ConversationType: strings.TrimSpace(virtualTurn.ConversationType),
			ChannelID:        strings.TrimSpace(virtualTurn.ChannelID),
			ChannelName:      strings.TrimSpace(virtualTurn.ChannelName),
			Addressing:       virtualTurn.Addressing,
		},
		RawReceivedAt: time.Now().UTC(),
	}
	if harness.acpSession != nil {
		return harness.runTurnOverACP(ctx, event, func() VirtualTurnResult {
			return harness.observedTurnResult(reactionStartIndex, modelCallStartIndex, modelRequestStartIndex)
		})
	}
	runtimeResult, errorValue := harness.handleTurn(ctx, virtualTurn, event)
	if errorValue != nil {
		return VirtualTurnResult{}, errorValue
	}
	turnResult := harness.observedTurnResult(reactionStartIndex, modelCallStartIndex, modelRequestStartIndex)
	turnResult.Handled = runtimeResult.Handled
	turnResult.Ignored = runtimeResult.Ignored
	turnResult.Reason = runtimeResult.Reason
	turnResult.TaskRunID = runtimeResult.TaskRunID
	if strings.TrimSpace(runtimeResult.TaskRunID) != "" {
		taskRun, isFound := harness.taskRunService.FindTaskRun(runtimeResult.TaskRunID)
		if !isFound {
			return VirtualTurnResult{}, errors.New("virtual turn task run not found")
		}
		turnResult.TaskStatus = taskRun.Status
		turnResult.FailureReason = taskRun.FailureReason
		turnResult.Events = harness.taskEventService.ListTaskEvent(runtimeResult.TaskRunID)
	}
	if strings.TrimSpace(runtimeResult.ReplyDispatchID) == "" {
		return turnResult, nil
	}
	outboundReply, outboundReplyTarget, isFound := harness.adapter.FindReply(runtimeResult.ReplyDispatchID)
	if !isFound {
		return VirtualTurnResult{}, fmt.Errorf("virtual turn reply dispatch %q was not recorded", runtimeResult.ReplyDispatchID)
	}
	turnResult.DidReply = true
	turnResult.FinishMessage = outboundReply.Message
	turnResult.ChoiceLabels = choiceLabelsOf(outboundReply.Interaction)
	turnResult.ReplyTargetID = outboundReplyTarget.ReplyTargetID
	turnResult.Attachments = outboundReply.Attachments
	return turnResult, nil
}

func (harness *VirtualSessionHarness) observedTurnResult(reactionStartIndex int, modelCallStartIndex int, modelRequestStartIndex int) VirtualTurnResult {
	return VirtualTurnResult{
		Reactions:               harness.adapter.ReactionsSince(reactionStartIndex),
		LanguageModelCallEvents: harness.modelCallsSince(modelCallStartIndex),
		ModelContext:            harness.modelContextSince(modelRequestStartIndex),
		ModelImagePartCount:     harness.modelImagePartCountSince(modelRequestStartIndex),
		UserModelImagePartCount: harness.userModelImagePartCountSince(modelRequestStartIndex),
	}
}

func virtualReplyTargetID(index int, virtualTurn VirtualTurn) string {
	if strings.TrimSpace(virtualTurn.ReplyTargetID) != "" {
		return strings.TrimSpace(virtualTurn.ReplyTargetID)
	}
	return virtualMessageID(index)
}

func virtualMessageID(index int) string {
	return fmt.Sprintf("virtual-message-%03d", index+1)
}

func (harness *VirtualSessionHarness) modelContextSince(startIndex int) string {
	if harness.requestRecorder == nil {
		return ""
	}
	parts := []string{}
	for _, request := range harness.requestRecorder.RequestsSince(startIndex) {
		if request.StructuredOutputSchema.Name != "bluecollar_agent_turn_action" {
			continue
		}
		for _, message := range request.Messages {
			parts = append(parts, message.Role+": "+virtualMessageText(message))
		}
		parts = append(parts, request.StructuredOutputSchema.Document)
	}
	return strings.Join(parts, "\n")
}

func virtualMessageText(message model.Message) string {
	texts := []string{}
	if message.Content != "" {
		texts = append(texts, message.Content)
	}
	for _, part := range message.Parts {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func (harness *VirtualSessionHarness) modelImagePartCountSince(startIndex int) int {
	return harness.modelImagePartCountByRoleSince(startIndex, "")
}

func (harness *VirtualSessionHarness) userModelImagePartCountSince(startIndex int) int {
	return harness.modelImagePartCountByRoleSince(startIndex, "user")
}

func (harness *VirtualSessionHarness) modelImagePartCountByRoleSince(startIndex int, role string) int {
	if harness.requestRecorder == nil {
		return 0
	}
	count := 0
	for _, request := range harness.requestRecorder.RequestsSince(startIndex) {
		if request.StructuredOutputSchema.Name != "bluecollar_agent_turn_action" {
			continue
		}
		for _, message := range request.Messages {
			if role != "" && message.Role != role {
				continue
			}
			for _, part := range message.Parts {
				if part.Type == "image" {
					count++
				}
			}
		}
	}
	return count
}

func (harness *VirtualSessionHarness) rememberTurn(virtualTurn VirtualTurn, turnResult VirtualTurnResult) {
	harness.adapter.RememberMessage(connectors.VisibleContextMessage{Speaker: "user", SpeakerCallingName: "샘플 님", SpeakerHandle: "sample", Text: virtualTurn.Prompt})
	if !turnResult.DidReply {
		return
	}
	harness.adapter.RememberMessage(connectors.VisibleContextMessage{Speaker: "assistant", SpeakerCallingName: "김인턴", SpeakerHandle: "internkim", Text: turnResult.FinishMessage})
}

func virtualRequestRecorder(languageModel llm.LanguageModelProvider) virtualLanguageModelRequestRecorder {
	recorder, _ := languageModel.(virtualLanguageModelRequestRecorder)
	return recorder
}

func virtualCallRecorder(languageModel llm.LanguageModelProvider) virtualLanguageModelCallRecorder {
	recorder, _ := languageModel.(virtualLanguageModelCallRecorder)
	return recorder
}

func (harness *VirtualSessionHarness) modelCallsSince(startIndex int) []VirtualLanguageModelCallEvent {
	if harness.callRecorder == nil {
		return nil
	}
	return harness.callRecorder.CallsSince(startIndex)
}

func (harness *VirtualSessionHarness) assertTurnResult(virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	if harness.scenario.FailOnLanguageModelError {
		if errorValue := assertLanguageModelCallsSucceeded(turnResult); errorValue != nil {
			return errorValue
		}
	}
	if harness.scenario.UseLooseAssertions {
		return assertLooseTurnResult(virtualTurn, turnResult)
	}
	return assertTurnResult(harness.workspacePath, virtualTurn, turnResult)
}

func assertLooseTurnResult(virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	if errorValue := assertResponseExpectation(virtualTurn, turnResult); errorValue != nil {
		return errorValue
	}
	if turnResult.TaskRunID != "" {
		switch turnResult.TaskStatus {
		case task.TaskStatusPlanned, task.TaskStatusRunning, task.TaskStatusInterrupted:
			return fmt.Errorf("expected terminal or waiting task status, got %s", turnResult.TaskStatus)
		}
	}
	return assertStructuralTurnExpectations(virtualTurn, turnResult)
}

func assertTaskDidNotFailUnexpectedly(virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	if strings.TrimSpace(string(virtualTurn.ExpectedTaskStatus)) != "" {
		return nil
	}
	if slices.Contains(virtualTurn.AllowedTaskStatuses, turnResult.TaskStatus) {
		return nil
	}
	if turnResult.TaskRunID == "" || turnResult.TaskStatus != task.TaskStatusFailed {
		return nil
	}
	return fmt.Errorf("task ended failed (failureReason=%q); set ExpectedTaskStatus explicitly to accept a failed task; events: %s", turnResult.FailureReason, summarizeEvents(turnResult.Events))
}

func informationalAssertionResults(virtualTurn VirtualTurn, turnResult VirtualTurnResult) []VirtualInformationalAssertion {
	results := []VirtualInformationalAssertion{}
	for _, toolName := range virtualTurn.ExpectedToolCalls {
		results = append(results, VirtualInformationalAssertion{
			Name:      "expected tool call " + toolName,
			Satisfied: succeededToolCallPresent(turnResult.Events, toolName),
			Detail:    toolName,
		})
	}
	if len(virtualTurn.ExpectedAnyToolCalls) > 0 {
		foundToolCall := ""
		for _, toolName := range virtualTurn.ExpectedAnyToolCalls {
			if requestedToolCallPresent(turnResult.Events, toolName) {
				foundToolCall = toolName
				break
			}
		}
		results = append(results, VirtualInformationalAssertion{
			Name:      "expected any tool call",
			Satisfied: foundToolCall != "",
			Detail:    foundToolCall,
		})
	}
	for toolName, expectedCount := range virtualTurn.ExpectedToolCallCounts {
		actualCount := countSucceededToolCalls(turnResult.Events, toolName)
		if expectedCount == 0 {
			actualCount = countRequestedToolCalls(turnResult.Events, toolName)
		}
		results = append(results, VirtualInformationalAssertion{
			Name:      "expected tool call count " + toolName,
			Satisfied: actualCount == expectedCount,
			Detail:    fmt.Sprintf("expected=%d actual=%d", expectedCount, actualCount),
		})
	}
	for _, fragment := range virtualTurn.ExpectedReplyFragments {
		results = append(results, VirtualInformationalAssertion{
			Name:      "expected reply fragment",
			Satisfied: strings.Contains(turnResult.FinishMessage, fragment),
			Detail:    fragment,
		})
	}
	for _, expectedEventCount := range virtualTurn.ExpectedEventCounts {
		actualCount := countEventsWithFragment(turnResult.Events, expectedEventCount.Name, expectedEventCount.BodyFragment)
		results = append(results, VirtualInformationalAssertion{
			Name:      "expected event count " + expectedEventCount.Name,
			Satisfied: expectedEventCount.isSatisfiedBy(actualCount),
			Detail:    expectedEventCount.describeAgainst(actualCount),
		})
	}
	return results
}

func assertTurnResult(workspacePath string, virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	if errorValue := assertResponseExpectation(virtualTurn, turnResult); errorValue != nil {
		return errorValue
	}
	for _, skillName := range virtualTurn.ExpectedSelectedSkills {
		if !selectedSkillDecisionPresent(turnResult.Events, skillName) {
			return fmt.Errorf("expected selected skill %q; events: %s", skillName, summarizeEvents(turnResult.Events))
		}
	}
	for _, toolName := range virtualTurn.ExpectedToolCalls {
		if !succeededToolCallPresent(turnResult.Events, toolName) {
			return fmt.Errorf("expected succeeded tool %q; events: %s", toolName, summarizeEvents(turnResult.Events))
		}
	}
	if len(virtualTurn.ExpectedAnyToolCalls) > 0 {
		foundToolCall := false
		for _, toolName := range virtualTurn.ExpectedAnyToolCalls {
			if requestedToolCallPresent(turnResult.Events, toolName) {
				foundToolCall = true
				break
			}
		}
		if !foundToolCall {
			return fmt.Errorf("expected at least one requested tool call from %v; events: %s", virtualTurn.ExpectedAnyToolCalls, summarizeEvents(turnResult.Events))
		}
	}
	for _, eventName := range virtualTurn.ExpectedEvents {
		if !eventsContain(turnResult.Events, eventName, "") {
			return fmt.Errorf("expected event %q; events: %s", eventName, summarizeEvents(turnResult.Events))
		}
	}
	for toolName, expectedCount := range virtualTurn.ExpectedToolCallCounts {
		if expectedCount == 0 {
			if actualCount := countRequestedToolCalls(turnResult.Events, toolName); actualCount != 0 {
				return fmt.Errorf("expected no requested %s calls, got %d; events: %s", toolName, actualCount, summarizeEvents(turnResult.Events))
			}
			continue
		}
		if actualCount := countSucceededToolCalls(turnResult.Events, toolName); actualCount != expectedCount {
			return fmt.Errorf("expected %d succeeded %s calls, got %d; events: %s", expectedCount, toolName, actualCount, summarizeEvents(turnResult.Events))
		}
	}
	for _, expectedEventCount := range virtualTurn.ExpectedEventCounts {
		actualCount := countEventsWithFragment(turnResult.Events, expectedEventCount.Name, expectedEventCount.BodyFragment)
		if !expectedEventCount.isSatisfiedBy(actualCount) {
			return fmt.Errorf("event count %s: %s; events: %s", expectedEventCount.Name, expectedEventCount.describeAgainst(actualCount), summarizeEvents(turnResult.Events))
		}
	}
	for _, suffix := range virtualTurn.ExpectedAttachments {
		attachment, isFound := findAttachmentWithSuffix(turnResult.Attachments, suffix)
		if !isFound {
			return fmt.Errorf("expected attachment suffix %q, got %+v; events: %s", suffix, turnResult.Attachments, summarizeEvents(turnResult.Events))
		}
		if errorValue := validateAttachmentContent(workspacePath, attachment, suffix); errorValue != nil {
			return errorValue
		}
	}
	for _, expectedAttachmentFile := range virtualTurn.ExpectedAttachmentFiles {
		if errorValue := validateAttachmentFileExpectation(workspacePath, turnResult.Attachments, expectedAttachmentFile); errorValue != nil {
			return errorValue
		}
	}
	for _, expectedWorkspaceFile := range virtualTurn.ExpectedWorkspaceFiles {
		if errorValue := validateExpectedWorkspaceFile(workspacePath, expectedWorkspaceFile); errorValue != nil {
			return errorValue
		}
	}
	for _, forbiddenWorkspaceFile := range virtualTurn.ForbiddenWorkspaceFiles {
		if errorValue := validateForbiddenWorkspaceFile(workspacePath, forbiddenWorkspaceFile); errorValue != nil {
			return errorValue
		}
	}
	for _, fragment := range virtualTurn.ExpectedModelContexts {
		if !strings.Contains(turnResult.ModelContext, fragment) {
			return fmt.Errorf("expected model context fragment %q; events: %s", fragment, summarizeEvents(turnResult.Events))
		}
	}
	for _, fragment := range virtualTurn.ForbiddenModelContexts {
		if strings.Contains(turnResult.ModelContext, fragment) {
			return fmt.Errorf("forbidden model context fragment %q found", fragment)
		}
	}
	if strings.TrimSpace(virtualTurn.ExpectedReplyTargetID) != "" && turnResult.ReplyTargetID != strings.TrimSpace(virtualTurn.ExpectedReplyTargetID) {
		return fmt.Errorf("expected reply target %q, got %q", strings.TrimSpace(virtualTurn.ExpectedReplyTargetID), turnResult.ReplyTargetID)
	}
	if errorValue := assertReplyContentExpectations(virtualTurn, turnResult); errorValue != nil {
		return errorValue
	}
	return assertStructuralTurnExpectations(virtualTurn, turnResult)
}

func choiceLabelsOf(interaction *connectors.AskInteraction) []string {
	if interaction == nil {
		return nil
	}
	labels := []string{}
	for _, option := range interaction.Options {
		labels = append(labels, option.Label)
	}
	return labels
}

func assertReplyContentExpectations(virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	for _, fragment := range virtualTurn.ExpectedReplyFragments {
		if !strings.Contains(turnResult.FinishMessage, fragment) {
			return fmt.Errorf("expected reply fragment %q in %q; events: %s", fragment, turnResult.FinishMessage, summarizeEvents(turnResult.Events))
		}
	}
	for _, label := range virtualTurn.ExpectedChoiceLabels {
		if !slices.Contains(turnResult.ChoiceLabels, label) {
			return fmt.Errorf("expected the reply to offer the choice %q, it offered %q", label, turnResult.ChoiceLabels)
		}
	}
	for _, fragment := range virtualTurn.ForbiddenReplyFragments {
		if strings.Contains(turnResult.FinishMessage, fragment) {
			return fmt.Errorf("forbidden reply fragment %q found in %q", fragment, turnResult.FinishMessage)
		}
	}
	if virtualTurn.MinimumReplyLength > 0 && len([]rune(turnResult.FinishMessage)) < virtualTurn.MinimumReplyLength {
		return fmt.Errorf("expected reply length >= %d, got %d: %q", virtualTurn.MinimumReplyLength, len([]rune(turnResult.FinishMessage)), turnResult.FinishMessage)
	}
	return nil
}

func assertLanguageModelCallsSucceeded(turnResult VirtualTurnResult) error {
	remainingCuts := countEvents(turnResult.Events, agentcontract.TaskEventAgentModelCallCut)
	for _, event := range turnResult.LanguageModelCallEvents {
		if !event.IsError || event.WasCorrected {
			continue
		}
		if event.IsDeadlineExceeded && remainingCuts > 0 {
			remainingCuts--
			continue
		}
		return fmt.Errorf("language model call failed: %s", strings.TrimSpace(strings.Join([]string{event.Kind, event.SchemaName, event.Error}, " ")))
	}
	return nil
}

func assertResponseExpectation(virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	expectation := normalizedResponseExpectation(virtualTurn.ExpectedResponse)
	switch expectation {
	case VirtualResponseReply:
		if !virtualTurnResultDidReply(turnResult) {
			return fmt.Errorf("expected a text reply, got taskRunID=%q ignored=%v reason=%q", turnResult.TaskRunID, turnResult.Ignored, turnResult.Reason)
		}
	case VirtualResponseIgnore:
		if turnResult.TaskRunID != "" || turnResult.DidReply || len(turnResult.Reactions) > 0 {
			return fmt.Errorf("expected silent ignore, got taskRunID=%q reply=%v reactions=%v", turnResult.TaskRunID, turnResult.DidReply, turnResult.Reactions)
		}
	case VirtualResponseIgnoreOrReact:
		if turnResult.TaskRunID != "" || turnResult.DidReply {
			return fmt.Errorf("expected ignore or reaction only, got taskRunID=%q reply=%v", turnResult.TaskRunID, turnResult.DidReply)
		}
	case VirtualResponseReact:
		if turnResult.TaskRunID != "" || turnResult.DidReply || len(turnResult.Reactions) == 0 {
			return fmt.Errorf("expected reaction only, got taskRunID=%q reply=%v reactions=%v", turnResult.TaskRunID, turnResult.DidReply, turnResult.Reactions)
		}
	case VirtualResponseBackgroundAction:
		if turnResult.TaskRunID == "" || turnResult.DidReply {
			return fmt.Errorf("expected background action without reply, got taskRunID=%q reply=%v", turnResult.TaskRunID, turnResult.DidReply)
		}
	default:
		return fmt.Errorf("unknown expected response %q", expectation)
	}
	return nil
}

func virtualTurnResultDidReply(turnResult VirtualTurnResult) bool {
	return turnResult.DidReply || strings.TrimSpace(turnResult.FinishMessage) != ""
}

func normalizedResponseExpectation(expectation VirtualResponseExpectation) VirtualResponseExpectation {
	if strings.TrimSpace(string(expectation)) == "" {
		return VirtualResponseReply
	}
	return VirtualResponseExpectation(strings.TrimSpace(string(expectation)))
}

func assertStructuralTurnExpectations(virtualTurn VirtualTurn, turnResult VirtualTurnResult) error {
	if errorValue := assertTaskDidNotFailUnexpectedly(virtualTurn, turnResult); errorValue != nil {
		return errorValue
	}
	if virtualTurn.ForbidToolCalls {
		for _, event := range turnResult.Events {
			if toolName, isToolCall := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix); isToolCall {
				return fmt.Errorf("request forbids tool calls, but %s was requested", toolName)
			}
		}
	}
	for _, toolName := range virtualTurn.ExpectedExposedTools {
		if !exposedToolNamePresent(turnResult.Events, toolName) {
			return fmt.Errorf("expected exposed tool %q in agent.instructions_loaded; events: %s", toolName, summarizeEvents(turnResult.Events))
		}
	}
	for _, toolName := range virtualTurn.ForbiddenExposedTools {
		if exposedToolNamePresent(turnResult.Events, toolName) {
			return fmt.Errorf("expected tool %q to stay out of agent.instructions_loaded; events: %s", toolName, summarizeEvents(turnResult.Events))
		}
	}
	if virtualTurn.ExpectedValidityReviewPassed {
		if errorValue := assertValidityReviewPassed(turnResult.Events); errorValue != nil {
			return errorValue
		}
	}
	if errorValue := assertEventSubsequence(turnResult.Events, virtualTurn.ExpectedSequence); errorValue != nil {
		return errorValue
	}
	for _, forbiddenEvent := range virtualTurn.ForbiddenEvents {
		if eventsContain(turnResult.Events, forbiddenEvent, "") {
			return fmt.Errorf("forbidden event %q present; events: %s", forbiddenEvent, summarizeEvents(turnResult.Events))
		}
	}
	for _, fragment := range virtualTurn.ExpectedCheckpointReplies {
		if !checkpointRepliesContain(turnResult.Events, fragment) {
			return fmt.Errorf("expected checkpoint reply fragment %q; checkpoint replies: %v", fragment, checkpointReplyMessages(turnResult.Events))
		}
	}
	if strings.TrimSpace(string(virtualTurn.ExpectedTaskStatus)) != "" && turnResult.TaskStatus != virtualTurn.ExpectedTaskStatus {
		return fmt.Errorf("expected task status %q, got %q", virtualTurn.ExpectedTaskStatus, turnResult.TaskStatus)
	}
	if len(virtualTurn.AllowedTaskStatuses) > 0 && !slices.Contains(virtualTurn.AllowedTaskStatuses, turnResult.TaskStatus) {
		return fmt.Errorf("expected one of task statuses %q, got %q", virtualTurn.AllowedTaskStatuses, turnResult.TaskStatus)
	}
	return nil
}

func assertEventSubsequence(events []task.TaskEvent, expectedNames []string) error {
	if len(expectedNames) == 0 {
		return nil
	}
	matchIndex := 0
	for _, event := range events {
		if matchIndex < len(expectedNames) && event.Name == expectedNames[matchIndex] {
			matchIndex++
		}
	}
	if matchIndex < len(expectedNames) {
		return fmt.Errorf("expected event subsequence %v, matched %d; events: %s", expectedNames, matchIndex, summarizeEvents(events))
	}
	return nil
}

func checkpointReplyMessages(events []task.TaskEvent) []string {
	messages := []string{}
	for _, event := range events {
		if event.Name != agentcontract.TaskEventAgentCheckpointSent {
			continue
		}
		message := checkpointReplyMessage(event.Body)
		if message != "" {
			messages = append(messages, message)
		}
	}
	return messages
}

func checkpointReplyMessage(body string) string {
	document := struct {
		Message string `json:"message"`
	}{}
	_ = json.Unmarshal([]byte(body), &document)
	return document.Message
}

func checkpointRepliesContain(events []task.TaskEvent, fragment string) bool {
	for _, message := range checkpointReplyMessages(events) {
		if strings.Contains(message, fragment) {
			return true
		}
	}
	return false
}

func validateExpectedWorkspaceFile(workspacePath string, expectation VirtualWorkspaceFileExpectation) error {
	matches, errorValue := globWorkspace(workspacePath, expectation.PathGlob)
	if errorValue != nil {
		return errorValue
	}
	if len(matches) == 0 {
		return fmt.Errorf("expected workspace file matching %q", expectation.PathGlob)
	}
	sort.Strings(matches)
	content, errorValue := os.ReadFile(matches[len(matches)-1])
	if errorValue != nil {
		return errorValue
	}
	document := string(content)
	for _, fragment := range expectation.ContainsFragments {
		if !strings.Contains(document, fragment) {
			return fmt.Errorf("expected %s to contain %q", matches[len(matches)-1], fragment)
		}
	}
	for _, fragment := range expectation.ForbiddenFragments {
		if strings.Contains(document, fragment) {
			return fmt.Errorf("expected %s not to contain %q", matches[len(matches)-1], fragment)
		}
	}
	for fragment, expectedCount := range expectation.FragmentCounts {
		if actualCount := strings.Count(document, fragment); actualCount != expectedCount {
			return fmt.Errorf("expected %s to contain %q %d times, got %d", matches[len(matches)-1], fragment, expectedCount, actualCount)
		}
	}
	return nil
}

const anyDepthGlobSegment = "**/"

func globWorkspace(workspacePath string, pathGlob string) ([]string, error) {
	prefix, suffix, isAnyDepth := strings.Cut(pathGlob, anyDepthGlobSegment)
	if !isAnyDepth {
		return filepath.Glob(filepath.Join(workspacePath, pathGlob))
	}
	matches := []string{}
	errorValue := filepath.WalkDir(filepath.Join(workspacePath, prefix), func(path string, entry fs.DirEntry, walkError error) error {
		if walkError != nil || !entry.IsDir() {
			return walkError
		}
		found, globError := filepath.Glob(filepath.Join(path, suffix))
		matches = append(matches, found...)
		return globError
	})
	return matches, errorValue
}

func validateForbiddenWorkspaceFile(workspacePath string, pathGlob string) error {
	matches, errorValue := filepath.Glob(filepath.Join(workspacePath, pathGlob))
	if errorValue != nil {
		return errorValue
	}
	if len(matches) > 0 {
		return fmt.Errorf("forbidden workspace file matching %q remains: %s", pathGlob, matches[0])
	}
	return nil
}

func summarizeEvents(events []task.TaskEvent) string {
	parts := []string{}
	for _, event := range events {
		body := event.Body
		if len(body) > 160 {
			body = body[:160] + "..."
		}
		parts = append(parts, event.Name+"="+body)
	}
	return strings.Join(parts, " | ")
}

func eventsContain(events []task.TaskEvent, name string, bodyFragment string) bool {
	for _, event := range events {
		if event.Name == name && strings.Contains(event.Body, bodyFragment) {
			return true
		}
	}
	return false
}

func selectedSkillDecisionPresent(events []task.TaskEvent, skillName string) bool {
	for _, event := range events {
		if event.Name != agentcontract.TaskEventAgentInstructionsLoaded {
			continue
		}
		var body struct {
			SkillDecisions []agentcontract.SkillSelectionDecision `json:"skillDecisions"`
		}
		if json.Unmarshal([]byte(event.Body), &body) != nil {
			continue
		}
		for _, skillDecision := range body.SkillDecisions {
			if skillDecision.Name == skillName && skillDecision.Status == "selected" {
				return true
			}
		}
	}
	return false
}

func countEvents(events []task.TaskEvent, name string) int {
	count := 0
	for _, event := range events {
		if event.Name == name {
			count++
		}
	}
	return count
}

func toolRequestedEventName(toolName string) string {
	return agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventRequestedSuffix)
}

func toolResultEventName(toolName string) string {
	return agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix)
}

func requestedToolCallPresent(events []task.TaskEvent, toolName string) bool {
	return eventsContain(events, agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventRequestedSuffix), toolName)
}

func countRequestedToolCalls(events []task.TaskEvent, toolName string) int {
	return countEvents(events, agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventRequestedSuffix))
}

func succeededToolCallPresent(events []task.TaskEvent, toolName string) bool {
	return countSucceededToolCalls(events, toolName) > 0
}

func countSucceededToolCalls(events []task.TaskEvent, toolName string) int {
	count := 0
	for _, event := range events {
		if event.Name != agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix) {
			continue
		}
		var observation struct {
			Failure json.RawMessage `json:"failure"`
		}
		if json.Unmarshal([]byte(event.Body), &observation) != nil {
			continue
		}
		if len(observation.Failure) == 0 || string(observation.Failure) == "null" {
			count++
		}
	}
	return count
}

func exposedToolNamePresent(events []task.TaskEvent, toolName string) bool {
	for _, event := range events {
		if event.Name != agentcontract.TaskEventAgentInstructionsLoaded {
			continue
		}
		var body struct {
			ExposedToolNames []string `json:"exposedToolNames"`
		}
		if json.Unmarshal([]byte(event.Body), &body) != nil {
			continue
		}
		for _, exposedToolName := range body.ExposedToolNames {
			if exposedToolName == toolName {
				return true
			}
		}
	}
	return false
}

func assertValidityReviewPassed(events []task.TaskEvent) error {
	lastReviewPassed := false
	reviewCount := 0
	for _, event := range events {
		if event.Name != agentcontract.TaskEventAgentValidityReview {
			continue
		}
		var body struct {
			Passed bool `json:"passed"`
		}
		if json.Unmarshal([]byte(event.Body), &body) != nil {
			return fmt.Errorf("agent.validity_review body is not valid JSON: %s", event.Body)
		}
		reviewCount++
		lastReviewPassed = body.Passed
	}
	if reviewCount == 0 {
		return fmt.Errorf("expected an agent.validity_review event; events: %s", summarizeEvents(events))
	}
	if !lastReviewPassed {
		return fmt.Errorf("expected the final agent.validity_review to pass; events: %s", summarizeEvents(events))
	}
	return nil
}

func countEventsWithFragment(events []task.TaskEvent, name string, bodyFragment string) int {
	count := 0
	for _, event := range events {
		if event.Name != name {
			continue
		}
		if bodyFragment != "" && !strings.Contains(event.Body, bodyFragment) {
			continue
		}
		count++
	}
	return count
}

func findAttachmentWithSuffix(attachments []toolcontract.FileAttachment, suffix string) (toolcontract.FileAttachment, bool) {
	for _, attachment := range attachments {
		if strings.HasSuffix(attachment.Filename, suffix) || strings.HasSuffix(attachment.DevicePath, suffix) {
			return attachment, true
		}
	}
	return toolcontract.FileAttachment{}, false
}

func validateAttachmentContent(workspacePath string, attachment toolcontract.FileAttachment, suffix string) error {
	path := localAttachmentPath(workspacePath, attachment)
	switch suffix {
	case ".docx":
		return validateDOCXAttachment(path, attachment)
	case ".pptx":
		return validatePPTXAttachment(path, attachment)
	case ".pdf":
		return validateFilePrefix(path, "%PDF")
	case ".html":
		return validateFileContains(path, "<html")
	case "-notes.txt":
		return validateNonEmptyFile(path)
	default:
		return validateNonEmptyFile(path)
	}
}

func validateAttachmentFileExpectation(workspacePath string, attachments []toolcontract.FileAttachment, expectation VirtualAttachmentFileExpectation) error {
	attachment, isFound := findAttachmentWithSuffix(attachments, expectation.Suffix)
	if !isFound {
		return fmt.Errorf("expected attachment suffix %q, got %+v", expectation.Suffix, attachments)
	}
	if errorValue := validateAttachmentContent(workspacePath, attachment, expectation.Suffix); errorValue != nil {
		return errorValue
	}
	path := localAttachmentPath(workspacePath, attachment)
	for _, fragment := range expectation.ContainsFragments {
		if errorValue := validateFileContains(path, fragment); errorValue != nil {
			return errorValue
		}
	}
	return nil
}

func localAttachmentPath(workspacePath string, attachment toolcontract.FileAttachment) string {
	devicePath := strings.TrimSpace(attachment.DevicePath)
	if devicePath == "/workspace" {
		return workspacePath
	}
	if strings.HasPrefix(devicePath, "/workspace/") {
		return filepath.Join(workspacePath, strings.TrimPrefix(devicePath, "/workspace/"))
	}
	return devicePath
}

func validatePPTXAttachment(path string, attachment toolcontract.FileAttachment) error {
	reader, errorValue := zip.OpenReader(path)
	if errorValue != nil {
		return fmt.Errorf("attachment %s is not a valid pptx zip: %w", attachment.DevicePath, errorValue)
	}
	defer reader.Close()
	requiredEntries := map[string]bool{
		"[Content_Types].xml":             false,
		"ppt/presentation.xml":            false,
		"ppt/slides/slide1.xml":           false,
		"ppt/_rels/presentation.xml.rels": false,
	}
	for _, file := range reader.File {
		if _, isRequired := requiredEntries[file.Name]; isRequired {
			requiredEntries[file.Name] = true
		}
	}
	for name, isFound := range requiredEntries {
		if !isFound {
			return fmt.Errorf("attachment %s is missing pptx entry %s", attachment.DevicePath, name)
		}
	}
	return nil
}

func validateDOCXAttachment(path string, attachment toolcontract.FileAttachment) error {
	reader, errorValue := zip.OpenReader(path)
	if errorValue != nil {
		return fmt.Errorf("attachment %s is not a valid docx zip: %w", attachment.DevicePath, errorValue)
	}
	defer reader.Close()
	requiredEntries := []struct {
		name             string
		root             string
		requiredChildren []string
	}{
		{name: "[Content_Types].xml", root: "Types", requiredChildren: []string{"Override"}},
		{name: "word/document.xml", root: "document", requiredChildren: []string{"body"}},
		{name: "word/_rels/document.xml.rels", root: "Relationships", requiredChildren: []string{"Relationship"}},
	}
	for _, requiredEntry := range requiredEntries {
		content, errorValue := readDOCXEntry(reader, requiredEntry.name)
		if errorValue != nil {
			return fmt.Errorf("attachment %s is missing docx entry %s", attachment.DevicePath, requiredEntry.name)
		}
		if errorValue := validateDOCXXML(content, requiredEntry.root, requiredEntry.requiredChildren); errorValue != nil {
			return fmt.Errorf("attachment %s has invalid docx entry %s: %w", attachment.DevicePath, requiredEntry.name, errorValue)
		}
	}
	return nil
}

func readDOCXEntry(reader *zip.ReadCloser, name string) ([]byte, error) {
	for _, file := range reader.File {
		if file.Name != name {
			continue
		}
		handle, errorValue := file.Open()
		if errorValue != nil {
			return nil, errorValue
		}
		content, readError := io.ReadAll(handle)
		closeError := handle.Close()
		if readError != nil {
			return nil, readError
		}
		return content, closeError
	}
	return nil, os.ErrNotExist
}

type docxXMLDocument struct {
	XMLName  xml.Name
	Children []docxXMLChild `xml:",any"`
}

type docxXMLChild struct {
	XMLName xml.Name
}

func validateDOCXXML(content []byte, expectedRoot string, requiredChildren []string) error {
	document := docxXMLDocument{}
	if errorValue := xml.Unmarshal(content, &document); errorValue != nil {
		return errorValue
	}
	if document.XMLName.Local != expectedRoot {
		return fmt.Errorf("expected XML root %s, got %s", expectedRoot, document.XMLName.Local)
	}
	childrenSeen := map[string]bool{}
	for _, child := range document.Children {
		for _, requiredChild := range requiredChildren {
			if child.XMLName.Local == requiredChild {
				childrenSeen[requiredChild] = true
			}
		}
	}
	for _, requiredChild := range requiredChildren {
		if childrenSeen[requiredChild] {
			continue
		}
		return fmt.Errorf("XML root %s has no %s child", expectedRoot, requiredChild)
	}
	return nil
}

func validateFilePrefix(path string, prefix string) error {
	content, errorValue := os.ReadFile(path)
	if errorValue != nil {
		return errorValue
	}
	if !strings.HasPrefix(string(content), prefix) {
		return fmt.Errorf("attachment %s does not start with %q", path, prefix)
	}
	return nil
}

func validateFileContains(path string, fragment string) error {
	content, errorValue := os.ReadFile(path)
	if errorValue != nil {
		return errorValue
	}
	if !strings.Contains(strings.ToLower(string(content)), strings.ToLower(fragment)) {
		return fmt.Errorf("attachment %s does not contain %q", path, fragment)
	}
	return nil
}

func validateNonEmptyFile(path string) error {
	information, errorValue := os.Stat(path)
	if errorValue != nil {
		return errorValue
	}
	if information.Size() <= 0 {
		return fmt.Errorf("attachment %s is empty", path)
	}
	return nil
}

func prepareArtifactDirectory(scenario VirtualSessionScenario) (string, error) {
	rootPath := strings.TrimSpace(scenario.ArtifactDirectoryPath)
	if rootPath == "" {
		return os.MkdirTemp("", "blueclaw-e2e-*")
	}
	absoluteRootPath, errorValue := filepath.Abs(rootPath)
	if errorValue != nil {
		return "", errorValue
	}
	artifactPath := filepath.Join(absoluteRootPath, scenario.Name+"-"+time.Now().UTC().Format("20060102T150405.000000000"))
	return artifactPath, os.MkdirAll(artifactPath, 0700)
}

func prepareNeutralWorkspace(artifactPath string) (string, error) {
	return prepareNeutralDirectory(filepath.Join(artifactPath, "workspace"), "workspace-")
}

func prepareNeutralDirectory(recordedPath string, neutralPrefix string) (string, error) {
	if errorValue := os.MkdirAll(recordedPath, 0700); errorValue != nil {
		return "", errorValue
	}
	neutralPath, errorValue := os.MkdirTemp("", neutralPrefix)
	if errorValue != nil {
		return "", errorValue
	}
	if errorValue := os.Remove(neutralPath); errorValue != nil {
		return "", errorValue
	}
	return neutralPath, os.Symlink(recordedPath, neutralPath)
}

func allowedToolsOrDefault(allowedTools []string) []string {
	if len(allowedTools) > 0 {
		return append([]string{}, allowedTools...)
	}
	return []string{"conversation_history", "memory_search", "bash", "ask_input", "read", "file_read", "write", "edit", "file_deliver"}
}

func terminalConfiguration(workspacePath string) config.TerminalConfiguration {
	return config.TerminalConfiguration{
		Mode:                  "native",
		WorkspaceRootPath:     workspacePath,
		TimeoutSecond:         120,
		OutputMaxBytes:        32768,
		SessionMaxCount:       2,
		AllowNetwork:          true,
		AllowInteractiveShell: true,
	}
}

func testPolicyProjection() policy.PolicyProjection {
	return policy.PolicyProjectionService{}.ReplacePolicyProjectionTransactionally(testPolicyDocument())
}

func testPolicyDocument() policy.PolicyDocument {
	return policy.PolicyDocument{
		People: []policy.PersonPolicy{{
			PersonID:    "person-1",
			DisplayName: "샘플",
			Emails:      []string{"sample@example.com"},
			Circles:     []string{"member"},
		}},
		Circles: []policy.CirclePolicy{{
			CircleID:               "member",
			DisplayName:            "Member",
			WorkspaceDirectoryPath: "/workspace/circles/member",
		}},
		Channels: []policy.ChannelPolicy{{
			Platform:               "virtual",
			ExternalConversationID: "virtual-conversation-1",
			ConversationType:       "test",
			DisplayName:            "Virtual Session",
			IsCollectEnabled:       true,
			IsReplyEnabled:         true,
		}},
		Retention: policy.RetentionPolicy{RawEventDays: 30},
	}
}

type virtualAdapter struct {
	mutex           sync.Mutex
	workspacePath   string
	progressBarrier *virtualProgressBarrier
	replies         map[string]virtualReply
	reactions       []connectors.ReactionTarget
	history         []connectors.VisibleContextMessage
	hostedContents  map[string][]byte
}

type virtualProgressBarrier struct {
	arrived chan struct{}
	once    sync.Once
	block   bool
}

type virtualReply struct {
	target connectors.ReplyTarget
	reply  connectors.OutboundReply
}

func (adapter *virtualAdapter) Name() string { return "virtual" }

func (adapter *virtualAdapter) ParseHTTPEvent(context.Context, *http.Request) (connectors.HTTPParseResult, error) {
	return connectors.HTTPParseResult{}, errors.New("virtual adapter does not parse http")
}

func (adapter *virtualAdapter) ResolveIdentity(context.Context, string) (identity.PlatformAccountIdentity, error) {
	return identity.PlatformAccountIdentity{
		Platform:       "virtual",
		ExternalUserID: "user-1",
		Email:          "sample@example.com",
		DisplayName:    "샘플",
	}, nil
}

func (adapter *virtualAdapter) prepareProgressBarrier(block bool) {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	adapter.progressBarrier = &virtualProgressBarrier{arrived: make(chan struct{}), block: block}
}

func (adapter *virtualAdapter) StartProgress(contextValue context.Context, _ connectors.ReplyTarget) error {
	adapter.mutex.Lock()
	progressBarrier := adapter.progressBarrier
	adapter.mutex.Unlock()
	if progressBarrier != nil {
		progressBarrier.once.Do(func() { close(progressBarrier.arrived) })
	}
	if progressBarrier != nil && progressBarrier.block {
		<-contextValue.Done()
	}
	return nil
}

func (adapter *virtualAdapter) progressArrivedChannel() <-chan struct{} {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	if adapter.progressBarrier == nil {
		return nil
	}
	return adapter.progressBarrier.arrived
}

func (adapter *virtualAdapter) ReplyCount() int {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	return len(adapter.replies)
}

func (adapter *virtualAdapter) StopProgress(context.Context, connectors.ReplyTarget) error {
	return nil
}

func (adapter *virtualAdapter) SendReply(_ context.Context, target connectors.ReplyTarget, reply connectors.OutboundReply) (string, error) {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	if adapter.replies == nil {
		adapter.replies = map[string]virtualReply{}
	}
	dispatchID := fmt.Sprintf("virtual-dispatch-%03d", len(adapter.replies)+1)
	adapter.replies[dispatchID] = virtualReply{target: target, reply: reply}
	return dispatchID, nil
}

func (adapter *virtualAdapter) FindReply(dispatchID string) (connectors.OutboundReply, connectors.ReplyTarget, bool) {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	reply, isFound := adapter.replies[dispatchID]
	return reply.reply, reply.target, isFound
}

func (adapter *virtualAdapter) AddReaction(_ context.Context, target connectors.ReactionTarget) error {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	adapter.reactions = append(adapter.reactions, target)
	return nil
}

func (adapter *virtualAdapter) ReactionCount() int {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	return len(adapter.reactions)
}

func (adapter *virtualAdapter) ReactionsSince(startIndex int) []connectors.ReactionTarget {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	if startIndex < 0 || startIndex > len(adapter.reactions) {
		startIndex = 0
	}
	return append([]connectors.ReactionTarget{}, adapter.reactions[startIndex:]...)
}

func (adapter *virtualAdapter) RememberMessage(message connectors.VisibleContextMessage) {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	adapter.history = append(adapter.history, message)
}

func (adapter *virtualAdapter) VisibleHistory() []connectors.VisibleContextMessage {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	return append([]connectors.VisibleContextMessage{}, adapter.history...)
}

func (adapter *virtualAdapter) FetchHistory(_ context.Context, historyCursor string, limit int) (connectors.VisibleContext, error) {
	historyCursor = strings.TrimSpace(historyCursor)
	if historyCursor == "" {
		return connectors.VisibleContext{}, nil
	}
	messages := adapter.VisibleHistory()
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	startIndex := max(0, len(messages)-limit)
	return connectors.VisibleContext{
		Messages:      messages[startIndex:],
		HasMoreBefore: startIndex > 0,
		HistoryCursor: historyCursor,
	}, nil
}

func (adapter *virtualAdapter) ImportInputAttachments(_ context.Context, request connectors.InputAttachmentImportRequest) (connectors.InputAttachmentImportResult, error) {
	attachments := []connectors.InputAttachment{}
	for _, attachment := range request.InputAttachments {
		importedAttachment, errorValue := adapter.importInputAttachment(request.TargetDirectoryPath, attachment)
		if errorValue != nil {
			return connectors.InputAttachmentImportResult{}, errorValue
		}
		attachments = append(attachments, importedAttachment)
	}
	return connectors.InputAttachmentImportResult{
		InputAttachments: attachments,
		InputParts:       virtualInputParts(attachments),
	}, nil
}

func (adapter *virtualAdapter) importInputAttachment(targetDirectoryPath string, attachment connectors.InputAttachment) (connectors.InputAttachment, error) {
	filename := firstNonEmptyVirtualString(attachment.Filename, attachment.FileID, "attachment.bin")
	content := adapter.hostedContent(attachment)
	virtualPath := strings.TrimRight(targetDirectoryPath, "/") + "/" + filename
	hostPath := filepath.Join(adapter.workspacePath, strings.TrimPrefix(virtualPath, "/workspace/"))
	if errorValue := os.MkdirAll(filepath.Dir(hostPath), 0700); errorValue != nil {
		return connectors.InputAttachment{}, errorValue
	}
	if errorValue := os.WriteFile(hostPath, content, 0600); errorValue != nil {
		return connectors.InputAttachment{}, errorValue
	}
	attachment.Path = virtualPath
	attachment.IsAvailable = true
	attachment.SizeBytes = int64(len(content))
	attachment.ContentType = firstNonEmptyVirtualString(attachment.ContentType, "application/octet-stream")
	return attachment, nil
}

func (adapter *virtualAdapter) hostedContent(attachment connectors.InputAttachment) []byte {
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	if content, isHosted := adapter.hostedContents[virtualAttachmentKey(attachment)]; isHosted {
		return content
	}
	return virtualPlaceholderContent(attachment)
}

func (adapter *virtualAdapter) receiveMessageAttachments(messageID string, attachments []connectors.InputAttachment) ([]connectors.InputAttachment, error) {
	received := make([]connectors.InputAttachment, 0, len(attachments))
	for attachmentIndex, attachment := range attachments {
		attachment = virtualMessageAttachment(messageID, attachmentIndex, attachment)
		if errorValue := adapter.hostContent(attachment); errorValue != nil {
			return nil, errorValue
		}
		attachment.ContentBase64 = ""
		received = append(received, attachment)
	}
	return received, nil
}

func (adapter *virtualAdapter) hostContent(attachment connectors.InputAttachment) error {
	encoded := strings.TrimSpace(attachment.ContentBase64)
	if encoded == "" {
		return nil
	}
	content, errorValue := base64.StdEncoding.DecodeString(encoded)
	if errorValue != nil {
		return fmt.Errorf("attachment %s carries contentBase64 that is not base64: %w", attachment.Filename, errorValue)
	}
	adapter.mutex.Lock()
	defer adapter.mutex.Unlock()
	if adapter.hostedContents == nil {
		adapter.hostedContents = map[string][]byte{}
	}
	adapter.hostedContents[virtualAttachmentKey(attachment)] = content
	return nil
}

func virtualAttachmentKey(attachment connectors.InputAttachment) string {
	return attachment.Platform + ":" + firstNonEmptyVirtualString(attachment.FileID, attachment.URL)
}

func virtualPlaceholderContent(attachment connectors.InputAttachment) []byte {
	contentType := strings.ToLower(strings.TrimSpace(attachment.ContentType))
	if strings.Contains(contentType, "html") || strings.HasSuffix(strings.ToLower(strings.TrimSpace(attachment.Filename)), ".html") {
		return []byte("<!doctype html><html><body><h1>Virtual HTML Title</h1><p>Automation workflow content</p></body></html>")
	}
	if strings.HasPrefix(contentType, "image/") {
		return []byte("virtual-image")
	}
	return []byte("virtual-file")
}

func virtualInputParts(attachments []connectors.InputAttachment) []agentcontract.AgentPart {
	parts := make([]agentcontract.AgentPart, 0, len(attachments))
	for _, attachment := range attachments {
		parts = append(parts, virtualInputPart(attachment))
	}
	return parts
}

func virtualInputPart(attachment connectors.InputAttachment) agentcontract.AgentPart {
	source := agentcontract.AgentPartSource{
		Platform:  attachment.Platform,
		MessageID: attachment.MessageID,
		FileID:    attachment.FileID,
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(attachment.ContentType)), "image/") {
		return agentcontract.AgentPart{
			Type: agentcontract.AgentPartTypeImage,
			Image: &agentcontract.AgentImagePart{
				MimeType:   attachment.ContentType,
				DataBase64: "dmlydHVhbC1pbWFnZQ==",
				Path:       attachment.Path,
				Filename:   attachment.Filename,
			},
			Source: source,
		}
	}
	return agentcontract.AgentPart{
		Type: agentcontract.AgentPartTypeFile,
		File: &agentcontract.AgentFilePart{
			Path:        attachment.Path,
			Filename:    attachment.Filename,
			ContentType: attachment.ContentType,
			SizeBytes:   attachment.SizeBytes,
		},
		Source: source,
	}
}

func virtualMessageAttachment(messageID string, attachmentIndex int, attachment connectors.InputAttachment) connectors.InputAttachment {
	attachment.Platform = firstNonEmptyVirtualString(attachment.Platform, "virtual")
	attachment.MessageID = firstNonEmptyVirtualString(attachment.MessageID, messageID)
	if strings.TrimSpace(attachment.FileID) == "" && strings.TrimSpace(attachment.URL) == "" {
		attachment.FileID = fmt.Sprintf("%s-file-%d", messageID, attachmentIndex+1)
	}
	return attachment
}

func firstNonEmptyVirtualString(values ...string) string {
	for _, value := range values {
		trimmedValue := strings.TrimSpace(value)
		if trimmedValue != "" {
			return trimmedValue
		}
	}
	return ""
}

type virtualMemoryModel struct{}

// The virtual session keeps exactly what the agent asked to remember, one
// statement per note, so a scenario reads back the sentence it wrote.
func (virtualMemoryModel) GenerateStructured(_ context.Context, request bluememo.StructuredRequest) (string, error) {
	if request.SchemaName == "memory_trigger" {
		return `{"phrases":[]}`, nil
	}
	content := request.Subject
	if marker := strings.LastIndex(content, "\nText\n"); marker >= 0 {
		content = content[marker+len("\nText\n"):]
	}
	content = strings.TrimSpace(content)
	if runes := []rune(content); len(runes) > bluememo.ContentCharacterLimit {
		content = string(runes[:bluememo.ContentCharacterLimit])
	}
	document, errorValue := json.Marshal(map[string]any{"propositions": []map[string]any{{
		"content": content, "isStatic": false, "occurredOn": "", "expiry": bluememo.ExpiryNone, "expiryDate": "",
	}}})
	if errorValue != nil {
		return "", errorValue
	}
	return string(document), nil
}

func actionFinishMessage(reply string) string {
	return `{"action":"reply","final":true,"message":` + quote(reply) + `,"goalStatus":"satisfied","goalSatisfied":true}`
}

func actionFinalReplyWithAttachment(reply string, path string) string {
	return `{"action":"reply","final":true,"message":` + quote(reply) + `,"attachments":[{"path":` + quote(path) + `}],"goalStatus":"satisfied","goalSatisfied":true}`
}

func actionReplyExpectingAnswer(question string) string {
	return `{"action":"reply","expectsAnswer":true,"message":` + quote(question) + `}`
}

func actionNoToolFallbackFinishMessage(reply string) string {
	return `{"action":"reply","final":true,"message":` + quote(reply) + `,"goalStatus":"satisfied","goalSatisfied":true,"failureResolution":"no_tool_fallback"}`
}

func actionFailMessage(reason string) string {
	return `{"action":"fail","message":` + quote(reason) + `,"reason":` + quote(reason) + `,"goalStatus":"blocked","goalSatisfied":false,"remainingWork":"The requested task could not complete.","executionStateUpdate":{}}`
}

func actionCallTool(toolName string, input string) string {
	return `{"action":"continue","toolName":` + quote(toolName) + `,"toolInput":` + input + `}`
}

// Shell-native file tools resolve paths through the OS, so the harness rewrites the /workspace root onto its temporary host root.
var shellNativeFileToolNames = map[string]bool{
	"read":         true,
	"write":        true,
	"file_read":    true,
	"edit":         true,
	"file_delete":  true,
	"file_preview": true,
	"file_deliver": true,
}

func materializeScriptedWorkspacePaths(workspaceRootPath string, actionResponses []string) []string {
	materialized := make([]string, len(actionResponses))
	for index, actionResponse := range actionResponses {
		materialized[index] = materializeScriptedActionWorkspacePaths(workspaceRootPath, actionResponse)
	}
	return materialized
}

func materializeScriptedActionWorkspacePaths(workspaceRootPath string, actionResponse string) string {
	var action map[string]any
	if json.Unmarshal([]byte(actionResponse), &action) != nil {
		return actionResponse
	}
	toolName, _ := action["toolName"].(string)
	if !shellNativeFileToolNames[toolName] {
		return actionResponse
	}
	toolInput, isObject := action["toolInput"].(map[string]any)
	if !isObject {
		return actionResponse
	}
	materializeWorkspacePathField(workspaceRootPath, toolInput)
	for _, fieldName := range []string{"edits", "files"} {
		entries, isArray := toolInput[fieldName].([]any)
		if !isArray {
			continue
		}
		for _, entry := range entries {
			if entryObject, isEntryObject := entry.(map[string]any); isEntryObject {
				materializeWorkspacePathField(workspaceRootPath, entryObject)
			}
		}
	}
	document, errorValue := json.Marshal(action)
	if errorValue != nil {
		return actionResponse
	}
	return string(document)
}

func materializeWorkspacePathField(workspaceRootPath string, document map[string]any) {
	path, isString := document["path"].(string)
	if !isString || !strings.HasPrefix(path, "/workspace/") {
		return
	}
	document["path"] = workspaceRootPath + strings.TrimPrefix(path, "/workspace")
}

func actionCallToolWithMessage(toolName string, message string, input string) string {
	return `{"action":"continue","toolName":` + quote(toolName) + `,"message":` + quote(message) + `,"toolInput":` + input + `}`
}

func quote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func firstAvailableLanguageModel(candidates ...model.LanguageModelProvider) model.LanguageModelProvider {
	for _, candidate := range candidates {
		if candidate != nil {
			return candidate
		}
	}
	return nil
}
