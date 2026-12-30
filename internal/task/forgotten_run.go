package task

import (
	"slices"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

var (
	eventsOfWhereARunCameFrom = []string{
		agentcontract.TaskEventTaskCreated,
		agentcontract.TaskEventAgentTaskSource,
		agentcontract.TaskEventAgentTaskLaunched,
		TaskEventLaunchOrigin,
		TaskEventRetryRequested,
		TaskEventRetrySource,
	}
	eventsOfWhatThePersonWrote = []string{
		agentcontract.TaskEventTaskSteerRequested,
		agentcontract.TaskEventTaskSteerApplied,
		TaskEventSteerPrompted,
		agentcontract.TaskEventConfirmationReplyClassified,
	}
	eventsOfWhatTheAgentSaid = []string{
		agentcontract.TaskEventAgentReplySent,
		agentcontract.TaskEventConnectorReplySent,
	}
	eventsOfWhoAskedToReadIt = []string{
		TaskEventRunContentRequested,
		TaskEventRunContentAnswered,
	}
	eventsOfHowARunEnded = []string{
		agentcontract.TaskEventTaskRunning,
		agentcontract.TaskEventTaskCompleted,
		agentcontract.TaskEventTaskFailed,
		agentcontract.TaskEventTaskCancelled,
		TaskEventToolResultsForgotten,
	}
)

func EventsAForgottenRunKeeps() []string {
	return slices.Concat(eventsOfWhereARunCameFrom, eventsOfWhatThePersonWrote, eventsOfWhatTheAgentSaid, eventsOfWhoAskedToReadIt, eventsOfHowARunEnded)
}
