package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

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
	ModelCalls             *ModelCallCapture
}

type ModelCallCapture struct {
	mutex   sync.Mutex
	records map[string]agentcontract.LLMCallRecord
}

func NewRehearsalTaskRuns() (*task.TaskRunService, *ModelCallCapture) {
	modelCalls := &ModelCallCapture{records: map[string]agentcontract.LLMCallRecord{}}
	taskEventService := task.NewTaskEventService()
	taskEventService.UseLLMCallRepository(modelCalls)
	return task.NewTaskRunService(taskEventService), modelCalls
}

func (capture *ModelCallCapture) InsertLLMCall(taskEvent agentcontract.TaskEvent, record agentcontract.LLMCallRecord) error {
	capture.mutex.Lock()
	defer capture.mutex.Unlock()
	capture.records[taskEvent.TaskEventID] = record
	return nil
}

func (capture *ModelCallCapture) recordsOf(events []agentcontract.TaskEvent) []agentcontract.LLMCallRecord {
	capture.mutex.Lock()
	defer capture.mutex.Unlock()
	records := []agentcontract.LLMCallRecord{}
	for _, event := range events {
		if event.Name != agentcontract.TaskEventLLMCall {
			continue
		}
		record, isCaptured := capture.records[event.TaskEventID]
		if !isCaptured && json.Unmarshal([]byte(event.Body), &record) != nil {
			continue
		}
		records = append(records, record)
	}
	return records
}

type Rehearsal struct {
	LearnedSkills []learning.Skill
}

type Rehearser struct {
	launcher        *TaskLauncher
	stageFor        func() RehearsalStage
	sessionCatalogs func(platform string, conversationID string) SessionCatalogs
}

func NewRehearser(launcher *TaskLauncher, stageFor func() RehearsalStage) *Rehearser {
	return &Rehearser{launcher: launcher, stageFor: stageFor}
}

func (rehearser *Rehearser) UseSessionCatalogs(sessionCatalogs func(platform string, conversationID string) SessionCatalogs) {
	rehearser.sessionCatalogs = sessionCatalogs
}

func (rehearser *Rehearser) Rehearse(ctx context.Context, experience learning.Experience, skills []learning.Skill) (learning.Rehearsal, error) {
	request, errorValue := rehearser.requestFor(experience)
	if errorValue != nil {
		return learning.Rehearsal{}, errorValue
	}
	rehearsal, hasTurnRun, errorValue := rehearser.rehearseOnce(ctx, request, skills)
	if errorValue == nil && !hasTurnRun {
		return learning.Rehearsal{ModelCalls: rehearsal.ModelCalls}, errors.New("the rehearsed turn never ran")
	}
	return rehearsal, errorValue
}

func (rehearser *Rehearser) rehearseOnce(ctx context.Context, request TaskLaunchRequest, skills []learning.Skill) (learning.Rehearsal, bool, error) {
	stage := rehearser.stageFor()
	if stage.Harness == nil || stage.TaskRunService == nil || stage.LaunchFailureCompleter == nil || stage.ModelCalls == nil {
		return learning.Rehearsal{}, false, errors.New("the rehearsal stage has no harness, ledger, failure completer or model call capture")
	}
	result, launchError := rehearser.launcher.rehearsingOn(stage, skills).launchTask(ctx, request)
	taskRun := result.TurnResult.TaskRun
	events := stage.TaskRunService.ListTaskEvent(taskRun.TaskRunID)
	outcome := learning.OutcomeOf(learning.RecordedRun{
		TaskRun:       taskRun,
		FinishMessage: result.TurnResult.FinishMessage,
		ToolNames:     result.ToolNames,
		Events:        events,
		LaunchError:   launchError,
	})
	rehearsal := learning.Rehearsal{Outcome: outcome, Reached: learnedSkillsReached(events), ModelCalls: stage.ModelCalls.recordsOf(events)}
	return rehearsal, launchError == nil && !hasLaunchStepError(events), nil
}

func learnedSkillsReached(events []agentcontract.TaskEvent) []string {
	reached := []string{}
	skillSearchRequested := agentcontract.ToolTaskEventName(toolcontract.SkillSearchToolName, agentcontract.ToolTaskEventRequestedSuffix)
	for _, event := range events {
		names := []string{}
		switch event.Name {
		case agentcontract.TaskEventAgentInstructionsLoaded:
			var loaded struct {
				ActiveGoal agentcontract.ActiveGoal `json:"activeGoal"`
			}
			if json.Unmarshal([]byte(event.Body), &loaded) == nil {
				names = loaded.ActiveGoal.SelectedSkillNames
			}
		case skillSearchRequested:
			var requested struct {
				Input skillSearchToolInput `json:"input"`
			}
			if json.Unmarshal([]byte(event.Body), &requested) == nil {
				names = []string{requested.Input.Name}
			}
		}
		for _, name := range names {
			if id, isLearned := strings.CutPrefix(strings.TrimSpace(name), learnedSkillNamePrefix); isLearned && !slices.Contains(reached, id) {
				reached = append(reached, id)
			}
		}
	}
	return reached
}

func hasLaunchStepError(events []agentcontract.TaskEvent) bool {
	for _, event := range events {
		if event.Name == agentcontract.TaskEventAgentLaunchStepError {
			return true
		}
	}
	return false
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
	if rehearser.sessionCatalogs != nil {
		catalogs := rehearser.sessionCatalogs(origin.Platform, origin.ConversationID)
		request.RecordCatalog = catalogs.Record
		request.ExternalCatalogs = catalogs.External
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
