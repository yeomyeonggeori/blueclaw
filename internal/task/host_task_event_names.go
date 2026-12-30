package task

import (
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	TaskEventBlueclawTaskExecutionDuration = "blueclaw.task.execution_duration"

	TaskEventAmbientDutyLaunch = "agent.ambient_duty_launch"

	TaskEventLaunchFailureReply  = "blueclaw.launch.failure_reply"
	TaskEventLaunchFailureReport = "blueclaw.launch.failure_report"
	TaskEventLaunchLimitReply    = "blueclaw.launch.limit_reply"
	TaskEventLaunchLimitStop     = "blueclaw.launch.limit_stop"
	TaskEventLaunchGoalBlocked   = "blueclaw.launch.goal_blocked"
	TaskEventLaunchOrigin        = "blueclaw.launch.origin"
	TaskEventSteerPrompted       = "blueclaw.steer.prompted"

	TaskEventRetryRequested = "task.retry_requested"
	TaskEventRetrySource    = "task.retry_source"

	TaskEventToolResultsForgotten = "blueclaw.tool_results.forgotten"
	TaskEventRunContentExpired    = "blueclaw.run_content.expired"
	TaskEventRunContentRequested  = "blueclaw.run_content.requested"
	TaskEventRunContentAnswered   = "blueclaw.run_content.answered"

	TaskEventConnectorFilesUndelivered     = "blueclaw.connector.files_undelivered"
	TaskEventConnectorStopOutboxSuppressed = "blueclaw.connector.stop_outbox_suppressed"
)

const CancelReasonStoppedInItsThread = "stopped_in_its_thread"

func IsAskRequestedEvent(eventName string) bool {
	return eventName == agentcontract.TaskEventAskRequested || eventName == agentcontract.TaskEventAgentInputRequested
}
