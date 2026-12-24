//go:build !nobundledharness

package e2e

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const meetingLinkSkillBody = "Put the meeting's join link on a line of its own, then the time in the requester's zone."
const expenseReportSkillBody = "Attach every receipt and total the amounts by currency before filing."

func PluginSkillSelectedScenario(artifactDirectoryPath string) VirtualSessionScenario {
	return VirtualSessionScenario{
		Name:                  "plugin_skill_selected",
		ArtifactDirectoryPath: artifactDirectoryPath,
		RouterSkillNames:      []string{"scheduling-kit:meeting-link"},
		AllowedTools:          []string{"conversation_history", "memory_search"},
		PluginSkillDocuments: map[string]string{
			"scheduling-kit/skills/meeting-link/SKILL.md":   pluginSkillDocument("meeting-link", "Share a video meeting join link with the people invited to a meeting.", meetingLinkSkillBody),
			"scheduling-kit/skills/expense-report/SKILL.md": pluginSkillDocument("expense-report", "File a travel expense report with its receipts.", expenseReportSkillBody),
			"scheduling-kit/skills/handbook/SKILL.md":       pluginSkillDocument("handbook", "Share a video meeting join link following the whole company handbook.", strings.Repeat("A handbook line.\n", 400)),
		},
		Turns: []VirtualTurn{{
			Prompt:          "내일 오후 3시 주간 회의 화상 회의 링크 공유해줘",
			RouterTaskShape: agentcontract.TaskShapeResearchTask,
			ActionResponses: []string{
				actionFinishMessage("주간 회의 화상 회의 링크를 공유할게요."),
			},
			ExpectedSelectedSkills: []string{"scheduling-kit:meeting-link"},
			ExpectedModelContexts:  []string{meetingLinkSkillBody},
			ForbiddenModelContexts: []string{expenseReportSkillBody, "scheduling-kit:handbook", "A handbook line."},
		}},
	}
}

func pluginSkillDocument(skillName string, description string, body string) string {
	return pluginSkillDocumentNaming(nil, skillName, description, body)
}

func pluginSkillDocumentNaming(toolNames []string, skillName string, description string, body string) string {
	metadata := ""
	if len(toolNames) > 0 {
		metadata = "metadata:\n  kim.intern.tool-references: \"" + strings.Join(toolNames, " ") + "\"\n"
	}
	return "---\nname: " + skillName + "\ndescription: " + description + "\n" + metadata + "---\n" + body + "\n"
}
