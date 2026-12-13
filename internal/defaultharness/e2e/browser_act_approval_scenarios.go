//go:build !nobundledharness

package e2e

import (
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func BrowserActAskedFirstScenario(artifactDirectoryPath string) VirtualSessionScenario {
	browserToolNames := []string{"browser_act"}
	return VirtualSessionScenario{
		Name:                  "browser_act_asked_first",
		ArtifactDirectoryPath: artifactDirectoryPath,
		AllowedTools:          browserToolNames,
		RouterTaskShape:       agentcontract.TaskShapeResearchTask,
		CapabilityToolNames:   browserToolNames,
		InitialToolNames:      browserToolNames,
		Turns: []VirtualTurn{{
			Prompt:                 "https://forms.example.test/signup 신청서에 이샘플이라고 적어줘. 보내기 전에 나한테 먼저 물어봐",
			RouterRequiredEvidence: browserToolNames,
			ActionResponses: []string{
				actionCallTool("browser_act", `{"commands":[["open","https://forms.example.test/signup"],["fill","@e2","이샘플"]]}`),
				actionCallTool("browser_act", `{"commands":[["click","@e1"]],"approvalRequired":true,"approvalReason":"신청서를 보내기 전에 먼저 물어봐 달라고 하셨습니다"}`),
			},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: toolResultEventName("browser_act"), BodyFragment: "[2 of 2]", Count: 1},
				{Name: agentcontract.TaskEventApprovalHoldOpened, BodyFragment: `"browser_act"`, Count: 1},
				{Name: toolResultEventName("browser_act"), BodyFragment: "[1 of 1]", Count: 0},
			},
			ExpectedEvents:     []string{agentcontract.TaskEventConfirmationRequested},
			ExpectedTaskStatus: task.TaskStatusWaitingApproval,
		}, {
			Prompt:         "응 보내",
			ReplyTargetID:  "virtual-message-001",
			IsThread:       threadReply(),
			RouterApproval: "approve",
			ActionResponses: []string{
				actionFinishMessage("신청서를 보냈습니다."),
			},
			ExpectedEventCounts: []VirtualEventCount{
				{Name: agentcontract.TaskEventApprovalHoldSpent, BodyFragment: `"browser_act"`, Count: 1},
				{Name: toolResultEventName("browser_act"), BodyFragment: "[1 of 1]", Count: 1},
			},
			ExpectedReplyFragments: []string{"보냈습니다"},
		}},
	}
}
