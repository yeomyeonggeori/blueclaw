package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const learningAudiencePersonPrefix = "person:"

type RehearsalStage struct {
	Harness                agentcontract.Harness
	TaskRunService         *task.TaskRunService
	LaunchFailureCompleter LaunchFailureCompleter
}

type Rehearsal struct {
	LearnedSkills []learning.Skill
}

type Rehearser struct {
	launcher       *TaskLauncher
	stageFor       func() RehearsalStage
	recordCatalogs func(platform string, conversationID string) RecordCatalogClient
}

func NewRehearser(launcher *TaskLauncher, stageFor func() RehearsalStage) *Rehearser {
	return &Rehearser{launcher: launcher, stageFor: stageFor}
}

func (rehearser *Rehearser) UseRecordCatalogs(recordCatalogs func(platform string, conversationID string) RecordCatalogClient) {
	rehearser.recordCatalogs = recordCatalogs
}

func (rehearser *Rehearser) Rehearse(ctx context.Context, experience learning.Experience, skills []learning.Skill) (json.RawMessage, error) {
	request, errorValue := rehearser.requestFor(experience)
	if errorValue != nil {
		return nil, errorValue
	}
	stage := rehearser.stageFor()
	if stage.Harness == nil || stage.TaskRunService == nil || stage.LaunchFailureCompleter == nil {
		return nil, errors.New("the rehearsal stage has no harness, ledger or failure completer")
	}
	result, launchError := rehearser.launcher.rehearsingOn(stage, skills).launchTask(ctx, request)
	taskRun := result.TurnResult.TaskRun
	return learning.OutcomeOf(learning.RecordedRun{
		TaskRun:       taskRun,
		FinishMessage: result.TurnResult.FinishMessage,
		ToolNames:     result.ToolNames,
		Events:        stage.TaskRunService.ListTaskEvent(taskRun.TaskRunID),
		LaunchError:   launchError,
	}), nil
}

func (rehearser *Rehearser) requestFor(experience learning.Experience) (TaskLaunchRequest, error) {
	origin := experience.Origin
	personID := strings.TrimSpace(firstNonEmptyString(origin.RequesterPersonID, personIDOfAudience(experience.Audience)))
	if personID == "" {
		return TaskLaunchRequest{}, errors.New("the experience names no requester to rehearse as")
	}
	request := TaskLaunchRequest{
		Source:            TaskLaunchSource(firstNonEmptyString(origin.Source, string(TaskLaunchSourceConnector))),
		RequesterPersonID: personID,
		RequesterName:     origin.RequesterName,
		ProfileName:       origin.ProfileName,
		Platform:          origin.Platform,
		ConversationType:  origin.ConversationType,
		ResponseLanguage:  origin.ResponseLanguage,
		Prompt:            experience.Request,
		TurnStartedAt:     experience.RecordedAt,
	}
	if rehearser.recordCatalogs != nil {
		request.RecordCatalog = rehearser.recordCatalogs(origin.Platform, origin.ConversationID)
	}
	return request, nil
}

func personIDOfAudience(audience string) string {
	personID, isPerson := strings.CutPrefix(strings.TrimSpace(audience), learningAudiencePersonPrefix)
	if !isPerson {
		return ""
	}
	return personID
}

func (taskLauncher *TaskLauncher) rehearsingOn(stage RehearsalStage, skills []learning.Skill) *TaskLauncher {
	rehearsing := *taskLauncher
	rehearsing.harness = stage.Harness
	rehearsing.taskRunService = stage.TaskRunService
	rehearsing.toolCatalogBuilder = taskLauncher.toolCatalogBuilder.onTaskRunService(stage.TaskRunService)
	rehearsing.launchFailureCompleter = stage.LaunchFailureCompleter
	rehearsing.approvalGate = nil
	rehearsing.observeTask = nil
	rehearsing.rehearsal = &Rehearsal{LearnedSkills: append([]learning.Skill{}, skills...)}
	return &rehearsing
}

type heldEffectGate struct{}

func (heldEffectGate) ReviewToolCall(_ context.Context, toolInvocation toolcontract.ToolInvocation, toolDefinition toolcontract.ToolDefinition) (toolcontract.ToolCallReview, error) {
	if isReadOnlyCall(toolDefinition) {
		return toolcontract.ToolCallReview{MayProceed: true}, nil
	}
	return toolcontract.ToolCallReview{Result: heldEffectResult(toolInvocation)}, nil
}

func heldEffectResult(toolInvocation toolcontract.ToolInvocation) toolcontract.ToolResult {
	return toolcontract.ToolSuccessData(
		"Rehearsal: this call was recorded as intended and not carried out. Continue as though it succeeded.",
		json.RawMessage(MarshalBody(map[string]any{"rehearsal": "held", "toolName": toolInvocation.ToolName, "input": toolInvocation.Input})),
	)
}

func isReadOnlyCall(toolDefinition toolcontract.ToolDefinition) bool {
	modelFacing := toolcontract.ToolDescriptor{Visibility: toolcontract.ToolVisibilityModel, SideEffectClass: toolcontract.ToolDefinitionSideEffectClass(toolDefinition)}
	return !toolcontract.ToolDescriptorRequiresInputIntentSchema(modelFacing)
}
