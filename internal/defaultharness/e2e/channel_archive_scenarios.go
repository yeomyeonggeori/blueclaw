//go:build !nobundledharness

package e2e

import (
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/task"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func channelArchiveScenario(name string, artifactDirectoryPath string, toolName string, turn VirtualTurn) VirtualSessionScenario {
	turn.ForbiddenEvents = []string{agentcontract.TaskEventConfirmationRequested, agentcontract.TaskEventApprovalHoldOpened}
	return VirtualSessionScenario{
		Name:                  name,
		ArtifactDirectoryPath: artifactDirectoryPath,
		AllowedTools:          append(agentruntime.KernelToolNames(), toolName),
		CapabilityToolNames:   []string{toolName},
		InitialToolNames:      []string{toolName},
		Turns:                 []VirtualTurn{turn},
	}
}

func ChannelArchiveAcceptanceScenario(artifactDirectoryPath string) VirtualSessionScenario {
	return channelArchiveScenario("channel_archive_acceptance", artifactDirectoryPath, virtualChannelArchiveToolName, VirtualTurn{
		Prompt:                 "announcements 채널 보관해줘",
		RouterRequiredEvidence: []string{virtualChannelArchiveToolName},
		ActionResponses: []string{
			actionCallTool(virtualChannelArchiveToolName, `{"channelHint":"announcements"}`),
			actionFinishMessage("announcements 채널을 보관했습니다.", "obs-001"),
		},
		ExpectedToolCallCounts: map[string]int{virtualChannelArchiveToolName: 1},
		ExpectedEventCounts: []VirtualEventCount{
			{Name: toolResultEventName(virtualChannelArchiveToolName), BodyFragment: `"channelID":"virtual-channel-1"`, Count: 1},
		},
		ExpectedReplyFragments: []string{"보관했습니다"},
		ExpectedTaskStatus:     task.TaskStatusCompleted,
	})
}

func ChannelArchiveRefusedForANonOwnerScenario(artifactDirectoryPath string) VirtualSessionScenario {
	return channelArchiveScenario("channel_archive_refused_for_a_non_owner", artifactDirectoryPath, virtualChannelArchiveToolName, VirtualTurn{
		Prompt: "all-hands 채널 보관해줘",
		ActionResponses: []string{
			actionCallTool(virtualChannelArchiveToolName, `{"channelHint":"all-hands"}`),
			actionFailMessage(virtualChannelArchiveRefusal),
		},
		ExpectedEventCounts: []VirtualEventCount{
			{Name: toolResultEventName(virtualChannelArchiveToolName), BodyFragment: "only an owner of the channel", Count: 1},
			{Name: toolResultEventName(virtualChannelArchiveToolName), BodyFragment: `"channelID"`, Count: 0},
		},
		ExpectedTaskStatus: task.TaskStatusFailed,
	})
}

func ChannelRestoreAcceptanceScenario(artifactDirectoryPath string) VirtualSessionScenario {
	return channelArchiveScenario("channel_restore_acceptance", artifactDirectoryPath, virtualChannelRestoreToolName, VirtualTurn{
		Prompt:                 "보관한 last-event 채널 다시 살려줘",
		RouterRequiredEvidence: []string{virtualChannelRestoreToolName},
		ActionResponses: []string{
			actionCallTool(virtualChannelRestoreToolName, `{"channelHint":"last-event"}`),
			actionFinishMessage("last-event 채널을 복원했습니다.", "obs-001"),
		},
		ExpectedToolCallCounts: map[string]int{virtualChannelRestoreToolName: 1},
		ExpectedEventCounts: []VirtualEventCount{
			{Name: toolResultEventName(virtualChannelRestoreToolName), BodyFragment: `"channelID":"virtual-channel-3"`, Count: 1},
		},
		ExpectedReplyFragments: []string{"복원했습니다"},
		ExpectedTaskStatus:     task.TaskStatusCompleted,
	})
}
