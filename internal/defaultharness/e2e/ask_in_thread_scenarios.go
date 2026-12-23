//go:build !nobundledharness

package e2e

import (
	"github.com/yeomyeonggeori/blueclaw/internal/approvalgate"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func ScheduledRunAnsweredByItsScheduleScenario(artifactDirectoryPath string) VirtualSessionScenario {
	return hostUpdateScenario("scheduled_run_answered_by_its_schedule", artifactDirectoryPath, true, []VirtualTurn{{
		Prompt:           "지금 바로 업데이트해줘",
		RunsScheduledRun: true,
		ActionResponses: []string{
			actionCallTool(virtualHostUpdateToolName, `{"isRequestedNow":true}`),
			actionFinishMessage("업데이트를 시작했어요."),
		},
		ExpectedEventCounts: []VirtualEventCount{
			{Name: approvalgate.TaskEventApprovalStandingGranted, BodyFragment: `"source":"schedule"`, Count: 1},
			{Name: agentcontract.TaskEventApprovalDecided, BodyFragment: `"decision":"approve","source":"schedule"`, Count: 1},
			{Name: agentcontract.TaskEventConfirmationRequested, Count: 0},
			{Name: toolResultEventName(virtualHostUpdateToolName), BodyFragment: `"status":"started"`, Count: 1},
		},
		ExpectedResponse:   VirtualResponseBackgroundAction,
		ExpectedTaskStatus: task.TaskStatusCompleted,
	}})
}
