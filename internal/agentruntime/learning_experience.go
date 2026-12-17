package agentruntime

import (
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/callrecord"
	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func LearningExperienceOf(request TaskLaunchRequest, result TaskLaunchResult, events []agentcontract.TaskEvent, launchError error, isAnsweredByAnExternalServer func(toolName string) bool) (learning.Experience, bool) {
	taskRun := result.TurnResult.TaskRun
	personID := strings.TrimSpace(request.RequesterPersonID)
	if strings.TrimSpace(taskRun.TaskRunID) == "" || personID == "" || !hasTaskRunEnded(taskRun.Status) {
		return learning.Experience{}, false
	}
	if callrecord.CalledAny(events, isAnsweredByAnExternalServer) {
		return learning.Experience{}, false
	}
	return learning.Experience{
		TaskID:     taskRun.TaskRunID,
		Audience:   learningAudiencePersonPrefix + personID,
		RecordedAt: time.Now().UTC(),
		Request:    request.Prompt,
		Outcome: learning.OutcomeOf(learning.RecordedRun{
			TaskRun:       taskRun,
			FinishMessage: result.TurnResult.FinishMessage,
			ToolNames:     result.ToolNames,
			Events:        events,
			LaunchError:   launchError,
		}),
		Tools: append([]string{}, result.ToolNames...),
		Origin: learning.Origin{
			Source:            string(request.Source),
			RequesterPersonID: personID,
			RequesterName:     request.RequesterName,
			ProfileName:       request.ProfileName,
			Platform:          request.Platform,
			ConversationID:    request.ConversationID,
			ConversationType:  request.ConversationType,
			ResponseLanguage:  request.ResponseLanguage,
		},
	}, true
}

func hasTaskRunEnded(status agentcontract.TaskStatus) bool {
	return status == agentcontract.TaskStatusCompleted || status == agentcontract.TaskStatusFailed || status == agentcontract.TaskStatusCancelled
}
