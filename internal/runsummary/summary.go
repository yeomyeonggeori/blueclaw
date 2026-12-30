package runsummary

import (
	"encoding/json"
	"slices"

	"github.com/yeomyeonggeori/blueclaw/internal/artifactpath"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type toolResult struct {
	agentcontract.ToolCallResult
	ArtifactPaths []string `json:"artifactPaths,omitempty"`
}

type loadedInstructions struct {
	SkillDecisions []agentcontract.SkillSelectionDecision `json:"skillDecisions"`
}

type artifact struct {
	ArtifactPaths []string `json:"artifactPaths"`
}

func OfEvents(events []agentcontract.TaskEvent) []agentcontract.TaskEvent {
	summarized := []agentcontract.TaskEvent{}
	for _, event := range events {
		if summary, isKept := ofEvent(event); isKept {
			summarized = append(summarized, summary)
		}
	}
	return summarized
}

func ForAnotherPerson(events []agentcontract.TaskEvent) []agentcontract.TaskEvent {
	visible := OfEvents(events)
	for index, event := range visible {
		switch {
		case slices.Contains(task.EventsAForgottenRunKeeps(), event.Name):
			visible[index].Body = "{}"
		case isToolEvent(event.Name, agentcontract.ToolTaskEventResultSuffix):
			visible[index].Body = marshal(agentcontract.ToolCallRecordOf[agentcontract.ToolCallResult](event.Body))
		}
	}
	return visible
}

func OfArtifacts(artifacts []task.TaskArtifact) []task.TaskArtifact {
	summarized := []task.TaskArtifact{}
	for _, stored := range artifacts {
		paths := distinctPathsIn(stored.Body)
		if len(paths) == 0 {
			continue
		}
		stored.Body = marshal(artifact{ArtifactPaths: paths})
		summarized = append(summarized, stored)
	}
	return summarized
}

func ofEvent(event agentcontract.TaskEvent) (agentcontract.TaskEvent, bool) {
	if slices.Contains(task.EventsAForgottenRunKeeps(), event.Name) {
		return event, true
	}
	summary, isKept := summaryOf(event)
	if !isKept {
		return agentcontract.TaskEvent{}, false
	}
	event.Body = marshal(summary)
	return event, true
}

func summaryOf(event agentcontract.TaskEvent) (any, bool) {
	switch {
	case event.Name == agentcontract.TaskEventLLMCall:
		return measurementsOf(event.Body), true
	case event.Name == agentcontract.TaskEventAgentInstructionsLoaded:
		return selectedSkillsOf(event.Body), true
	case isToolEvent(event.Name, agentcontract.ToolTaskEventRequestedSuffix):
		requested := agentcontract.ToolCallRecordOf[agentcontract.ToolCallRequested](event.Body)
		return agentcontract.ToolCallRequested{ObservationID: requested.ObservationID, ToolName: requested.ToolName, SideEffectClass: requested.SideEffectClass}, true
	case isToolEvent(event.Name, agentcontract.ToolTaskEventResultSuffix):
		return outcomeOf(event.Body), true
	case isToolEvent(event.Name, agentcontract.ToolTaskEventCancelledSuffix):
		cancelled := agentcontract.ToolCallRecordOf[agentcontract.ToolCallCancelled](event.Body)
		return agentcontract.ToolCallCancelled{ObservationID: cancelled.ObservationID, ToolName: cancelled.ToolName, TaskAttemptID: cancelled.TaskAttemptID, TerminalStatus: cancelled.TerminalStatus}, true
	}
	return nil, false
}

func isToolEvent(eventName string, suffix string) bool {
	_, isNamed := agentcontract.ToolTaskEventToolName(eventName, suffix)
	return isNamed
}

func outcomeOf(eventBody string) toolResult {
	result := agentcontract.ToolCallRecordOf[agentcontract.ToolCallResult](eventBody)
	return toolResult{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: result.ObservationID, Failure: failureOf(result.Failure)},
		ArtifactPaths:  distinctPathsIn(eventBody),
	}
}

func failureOf(failure *toolcontract.ToolFailure) *toolcontract.ToolFailure {
	if failure == nil {
		return nil
	}
	return &toolcontract.ToolFailure{
		Kind:             failure.Kind,
		Code:             failure.Code,
		Stage:            failure.Stage,
		RequiresApproval: failure.RequiresApproval,
		Retryable:        failure.Retryable,
		SafeRetry:        failure.SafeRetry,
		FailureClass:     failure.FailureClass,
		RetryPolicy:      failure.RetryPolicy,
	}
}

func selectedSkillsOf(eventBody string) loadedInstructions {
	var loaded loadedInstructions
	_ = json.Unmarshal([]byte(eventBody), &loaded)
	selected := loadedInstructions{SkillDecisions: []agentcontract.SkillSelectionDecision{}}
	for _, decision := range loaded.SkillDecisions {
		if decision.Status == "selected" {
			selected.SkillDecisions = append(selected.SkillDecisions, agentcontract.SkillSelectionDecision{Name: decision.Name, Status: decision.Status})
		}
	}
	return selected
}

func measurementsOf(eventBody string) agentcontract.LLMCallRecord {
	var record agentcontract.LLMCallRecord
	_ = json.Unmarshal([]byte(eventBody), &record)
	return agentcontract.LLMCallRecord{
		Kind:                   record.Kind,
		Purpose:                record.Purpose,
		Transport:              record.Transport,
		SchemaName:             record.SchemaName,
		Provider:               record.Provider,
		UpstreamProvider:       record.UpstreamProvider,
		Model:                  record.Model,
		ModelTier:              record.ModelTier,
		SelectedBackend:        record.SelectedBackend,
		FinishReason:           record.FinishReason,
		LatencyMS:              record.LatencyMS,
		PromptBytes:            record.PromptBytes,
		SchemaBytes:            record.SchemaBytes,
		ToolCount:              record.ToolCount,
		ToolBytes:              record.ToolBytes,
		ContentBytes:           record.ContentBytes,
		UsedFallback:           record.UsedFallback,
		PromptTokens:           record.PromptTokens,
		CompletionTokens:       record.CompletionTokens,
		TotalTokens:            record.TotalTokens,
		CachedPromptTokens:     record.CachedPromptTokens,
		CacheWriteTokens:       record.CacheWriteTokens,
		ReasoningTokens:        record.ReasoningTokens,
		CostUSD:                record.CostUSD,
		UpstreamInferenceCost:  record.UpstreamInferenceCost,
		IsError:                record.IsError,
		DiagnosticCategory:     record.DiagnosticCategory,
		DiagnosticFinishReason: record.DiagnosticFinishReason,
		QuestionCount:          record.QuestionCount,
		AttachmentsDescribed:   record.AttachmentsDescribed,
		Endpoint:               record.Endpoint,
	}
}

func distinctPathsIn(body string) []string {
	paths := []string{}
	for _, path := range artifactpath.Named(body) {
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths
}

func marshal(document any) string {
	body, errorValue := json.Marshal(document)
	if errorValue != nil {
		return "{}"
	}
	return string(body)
}
