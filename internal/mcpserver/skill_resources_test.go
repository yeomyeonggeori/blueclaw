package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func skillsWithText(count int) []agentcontract.SkillInstruction {
	skillInstructions := []agentcontract.SkillInstruction{}
	for index := range count {
		skillInstructions = append(skillInstructions, agentcontract.SkillInstruction{
			Name:        fmt.Sprintf("plugin:skill %d", index),
			Description: fmt.Sprintf("업무 %d를 안내한다", index),
			Prompt:      fmt.Sprintf("BODY OF %d. ", index) + strings.Repeat("do it this way ", 250),
			Source:      agentcontract.InstructionSource{Path: fmt.Sprintf("/plugins/skill-%d/SKILL.md", index)},
		})
	}
	return skillInstructions
}

func TestThousandsOfSkillsAreListedByWhatTheyAreForAndReadOneAtATime(t *testing.T) {
	offered := skillsWithText(4000)
	clientSession := connectedCatalogSession(t, RequesterToolSet{RequesterPersonID: "person-1", ToolSet: toolSetWithTheLoopsOwnTools(t), ToolAudience: ToolAudienceBare, Skills: offered})

	listedByName := map[string]*mcp.Resource{}
	for resource, errorValue := range clientSession.Resources(t.Context(), nil) {
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		skillInstruction, isSkill := agentcontract.SkillOfMeta(resource.Meta)
		if document, _ := json.Marshal(resource); !isSkill || strings.Contains(string(document), "BODY OF") {
			t.Fatalf("expected a skill listed without its text, got %s", document)
		}
		listedByName[skillInstruction.Name] = resource
	}
	if len(listedByName) != len(offered) {
		t.Fatalf("a skill missing from the list is one nobody can choose: %d of %d are listed", len(listedByName), len(offered))
	}

	result, errorValue := clientSession.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: listedByName["plugin:skill 3999"].URI})
	if errorValue != nil || len(result.Contents) != 1 || result.Contents[0].Text != offered[3999].Prompt {
		t.Fatalf("expected the text of the skill that was asked for, got %+v, %v", result, errorValue)
	}
}

func TestAnAgentWithSkillSearchOfItsOwnIsOfferedNoSkillResources(t *testing.T) {
	clientSession := connectedCatalogSession(t, RequesterToolSet{RequesterPersonID: "person-1", ToolSet: toolSetWithTheLoopsOwnTools(t), ToolAudience: ToolAudienceSelfEquipped, Skills: skillsWithText(2)})

	if capabilities := clientSession.InitializeResult().Capabilities; capabilities.Resources != nil {
		t.Fatalf("an external agent reads skills through skill_search, and a second way in would be shown to its model too: %+v", capabilities.Resources)
	}
}
