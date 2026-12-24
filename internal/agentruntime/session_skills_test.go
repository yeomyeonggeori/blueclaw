//go:build !nobundledharness

package agentruntime

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

var meetingSkill = agentcontract.SkillInstruction{
	Name:           "calendar-kit:meeting",
	Description:    "Books a meeting with a video link.",
	ToolReferences: []string{"calendar__create_event", "person_list"},
}

func aBuilderCarrying(skills ...agentcontract.SkillInstruction) (*ToolCatalogBuilder, *[]WithheldSkills) {
	toolCatalogBuilder, _ := aBuilderWith(aDescriptor("person_list", capability.AnsweredByRecord))
	toolCatalogBuilder.UseSkillSearch(&recordingSkillSearchRetriever{}, func() agentcontract.InstructionBundle {
		return agentcontract.InstructionBundle{Skills: skills}
	})
	reported := []WithheldSkills{}
	toolCatalogBuilder.UseWithheldSkillsReporter(func(withheldSkills WithheldSkills) {
		reported = append(reported, withheldSkills)
	})
	return toolCatalogBuilder, &reported
}

func aSessionCarryingTheCalendarServer(toolNames ...string) ToolCatalogRequest {
	descriptors := []capability.ToolDescriptor{}
	for _, toolName := range toolNames {
		descriptors = append(descriptors, anExternalDescriptor(toolName))
	}
	return aRequestWithAnExternalCatalog(&recordCatalogStandIn{}, "calendar", &recordCatalogStandIn{discovered: descriptors})
}

func namesOfSkills(skills []agentcontract.SkillInstruction) []string {
	names := []string{}
	for _, skill := range skills {
		names = append(names, skill.Name)
	}
	return names
}

func TestASkillNamingAnExternalToolIsOfferedInTheSessionThatCarriesItsServer(t *testing.T) {
	toolCatalogBuilder, reported := aBuilderCarrying(meetingSkill)

	names := namesOfSkills(toolCatalogBuilder.skillsFor(aSessionCarryingTheCalendarServer("calendar__create_event")))

	if !slices.Contains(names, meetingSkill.Name) || len(*reported) != 0 {
		t.Fatalf("the session carries every tool the skill names, yet it was offered %v and withheld %+v", names, *reported)
	}
}

func TestASkillIsWithheldAloudWhereTheSessionLacksAToolItNames(t *testing.T) {
	for sessionName, request := range map[string]ToolCatalogRequest{
		"without the server":               aRequestFrom(&recordCatalogStandIn{}, "sample@example.test"),
		"with the server but not the tool": aSessionCarryingTheCalendarServer("calendar__list_events"),
	} {
		toolCatalogBuilder, reported := aBuilderCarrying(meetingSkill)

		if skills := toolCatalogBuilder.skillsFor(request); len(skills) != 0 {
			t.Fatalf("a session %s was offered %v", sessionName, namesOfSkills(skills))
		}
		if len(*reported) != 1 || !reflect.DeepEqual((*reported)[0].MissingToolNamesBySkill, map[string][]string{meetingSkill.Name: {"calendar__create_event"}}) {
			t.Fatalf("a session %s must say which tool the skill lacks, it said %+v", sessionName, *reported)
		}
	}
}

func TestTheHarnessAndSkillSearchAreOfferedTheSameSkills(t *testing.T) {
	toolCatalogBuilder, _ := aBuilderCarrying(meetingSkill, agentcontract.SkillInstruction{Name: "broken", ToolReferences: []string{"no_such_tool"}})
	request := aSessionCarryingTheCalendarServer("calendar__create_event")

	listed := invokeSkillSearch(t, toolCatalogBuilder.BuildToolSet(request), json.RawMessage(`{}`))
	launched := NewTaskLauncher(nil, nil, toolCatalogBuilder).skillsForLaunch(TaskLaunchRequest{
		RequesterEmail:   request.RequesterEmail,
		RecordCatalog:    request.RecordCatalog,
		ExternalCatalogs: request.ExternalCatalogs,
	}, "default")

	if len(listed.Skills) != 1 || listed.Skills[0].Name != meetingSkill.Name || !reflect.DeepEqual(namesOfSkills(launched), []string{meetingSkill.Name}) {
		t.Fatalf("skill_search lists %+v and the harness is handed %v", listed.Skills, namesOfSkills(launched))
	}
}

func TestOnlyAnExternalServersToolMayBeNamedLikeOne(t *testing.T) {
	provider := capabilityToolProvider{descriptors: []CapabilityToolDescriptor{aDescriptor("calendar__create_event", capability.AnsweredByCompany)}}

	if _, errorValue := provider.ListTools(context.Background()); errorValue == nil {
		t.Fatal("a tool the company answers took an external server's name, so its answers would be handled as that server's")
	}
}

func TestNoToolTheRuntimeAnswersItselfIsNamedLikeAnExternalServers(t *testing.T) {
	for _, toolName := range append(KernelToolNames(), LocalToolNames()...) {
		if capability.IsExternalToolName(toolName) {
			t.Errorf("%s is answered by the runtime and named like an external server's tool", toolName)
		}
	}
}
