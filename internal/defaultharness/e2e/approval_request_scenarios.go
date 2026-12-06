//go:build !nobundledharness

package e2e

import (
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TaskAddAskedFirstAcceptanceScenario(artifactDirectoryPath string) VirtualSessionScenario {
	prompt := "보고서 쓰기를 업무로 추가해줘. 추가하기 전에 나한테 먼저 물어봐"
	askedFirst := `{"title":"보고서 쓰기","approvalRequired":true,"approvalReason":"추가하기 전에 먼저 물어봐 달라고 하셨습니다"}`
	return VirtualSessionScenario{
		Name:                   "task_add_asked_first_acceptance",
		ArtifactDirectoryPath:  artifactDirectoryPath,
		RouterRequiredEvidence: []string{"task_add"},
		ScriptedExecutionPlan: &agentcontract.ExecutionPlan{
			OriginalInstruction:     prompt,
			Summary:                 "보고서 쓰기를 업무로 추가하되 먼저 확인을 받는다",
			MissingInformation:      []string{},
			ContinuationInstruction: "보고서 쓰기를 업무로 추가한다",
		},
		AllowedTools:        append(agentruntime.KernelToolNames(), "task_add"),
		CapabilityToolNames: []string{"task_add"},
		InitialToolNames:    []string{"task_add"},
		Turns: []VirtualTurn{{
			Prompt:          prompt,
			ActionResponses: []string{actionCallTool("task_add", askedFirst)},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: toolRequestedEventName("task_add"), BodyFragment: `"approvalRequired":true`, Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: `"task_add"`, Count: 1},
				{Name: toolResultEventName("task_add"), BodyFragment: "task-1", Count: 0},
			},
			ExpectedEvents:     []string{agentcontract.TaskEventConfirmationRequested},
			ExpectedTaskStatus: task.TaskStatusWaitingApproval,
		}, {
			Prompt:         "응 추가해",
			ReplyTargetID:  "virtual-message-001",
			IsThread:       threadReply(),
			RouterApproval: "approve",
			ActionResponses: []string{
				actionFinishMessage("보고서 쓰기를 업무로 추가했습니다."),
			},
			ExpectedToolCalls: []string{"task_add"},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: toolResultEventName("task_add"), BodyFragment: "task-1", Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldSpent, BodyFragment: `"task_add"`, Count: 1},
			},
			ExpectedReplyFragments: []string{"보고서 쓰기", "추가했습니다"},
		}},
	}
}
