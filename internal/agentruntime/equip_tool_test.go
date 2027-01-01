//go:build !nobundledharness

package agentruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type needRecordingSelector struct {
	needs    []agentcontract.ToolSelectionNeed
	equipped agentcontract.EquippedTools
}

func (selector *needRecordingSelector) Equip(_ context.Context, need agentcontract.ToolSelectionNeed) (agentcontract.EquippedTools, error) {
	selector.needs = append(selector.needs, need)
	return selector.equipped, nil
}

func TestEquipLooksThroughTheSkillsThisSessionMayFollowAndNamesWhatItFinds(t *testing.T) {
	toolCatalogBuilder, _ := aBuilderCarrying(meetingSkill, agentcontract.SkillInstruction{Name: "broken", ToolReferences: []string{"no_such_tool"}})
	selector := &needRecordingSelector{equipped: agentcontract.EquippedTools{
		SelectedTools:  []agentcontract.SelectedTool{{Name: "calendar__create_event", Description: "Create an event"}},
		SelectedSkills: []agentcontract.SelectedSkill{{Name: meetingSkill.Name, Description: "Books a meeting"}},
	}}
	toolCatalogBuilder.UseToolSelector(selector)
	toolSet := toolCatalogBuilder.BuildToolSet(aSessionCarryingTheCalendarServer("calendar__create_event"))

	result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{ToolName: toolcontract.EquipToolName, Input: json.RawMessage(`{"need":"book a meeting with a video link"}`)})

	if errorValue != nil || result.Failed() {
		t.Fatalf("expected equip to answer, got %v %+v", errorValue, result.Failure)
	}
	if names := namesOfSkills(selector.needs[0].AvailableSkills); len(names) != 1 || names[0] != meetingSkill.Name {
		t.Fatalf("expected only the skill whose tools this session holds to be looked through, got %v", names)
	}
	for _, found := range []string{"- calendar__create_event — Create an event", "- " + meetingSkill.Name + " — Books a meeting"} {
		if !strings.Contains(result.Output.Content, found) {
			t.Fatalf("expected %q in the answer, got %q", found, result.Output.Content)
		}
	}
}
