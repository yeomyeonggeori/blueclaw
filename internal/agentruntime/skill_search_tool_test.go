package agentruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestSkillSearchListsEverySkillWithoutItsBody(t *testing.T) {
	instructions := make([]agentcontract.SkillInstruction, 0, 25)
	for index := 0; index < 25; index++ {
		instructions = append(instructions, agentcontract.SkillInstruction{
			Name:        fmt.Sprintf("skill-%02d", index),
			Description: fmt.Sprintf("Skill %02d", index),
		})
	}
	toolSet := canonicalSkillSearchToolSet(instructions)

	result := invokeSkillSearch(t, toolSet, json.RawMessage(`{}`))

	if result.Mode != skillSearchModeList || len(result.Skills) != len(instructions) {
		t.Fatalf("a skill missing from the list is one nobody can find, got %+v", result)
	}
	for _, skill := range result.Skills {
		if skill.ToolReferences == nil {
			t.Fatalf("expected normalized tool references, got %+v", skill)
		}
		if skill.Prompt != "" || skill.SourcePath != "" || skill.PromptTruncated != nil {
			t.Fatalf("expected list items to omit name-only fields, got %+v", skill)
		}
	}
}

func TestAListTooLongToReadSaysHowManySkillsItLeavesOut(t *testing.T) {
	instructions := make([]agentcontract.SkillInstruction, 0, 4000)
	for index := range 4000 {
		instructions = append(instructions, agentcontract.SkillInstruction{Name: fmt.Sprintf("skill-%04d", index), Description: strings.Repeat("what it is for ", 10)})
	}

	result := invokeSkillSearch(t, canonicalSkillSearchToolSet(instructions), json.RawMessage(`{}`))

	if len(result.Skills) == 0 || result.OmittedSkillCount != len(instructions)-len(result.Skills) {
		t.Fatalf("expected the list and the number left out to add up to %d, got %d and %d", len(instructions), len(result.Skills), result.OmittedSkillCount)
	}
	if byteCount := len(MarshalBody(result)); byteCount > maximumSkillListByteCount+1000 {
		t.Fatalf("expected a bounded list, got %d bytes", byteCount)
	}
}

func TestSkillSearchNameModeReturnsCanonicalPromptMetadata(t *testing.T) {
	longPrompt := strings.Repeat("a", maximumSkillSearchPromptLength+1)
	toolSet := canonicalSkillSearchToolSet([]agentcontract.SkillInstruction{{
		Name:           "office",
		Description:    "Create office documents.",
		Prompt:         longPrompt,
		ToolReferences: []string{"read"},
		Source:         agentcontract.InstructionSource{Path: "/host/private/workspace/skills/office/SKILL.md"},
	}})

	result := invokeSkillSearch(t, toolSet, json.RawMessage(`{"name":"OFFICE"}`))

	if result.Mode != skillSearchModeName || len(result.Skills) != 1 {
		t.Fatalf("expected one exact case-insensitive name result, got %+v", result)
	}
	skill := result.Skills[0]
	if len([]rune(skill.Prompt)) != maximumSkillSearchPromptLength || skill.PromptTruncated == nil || !*skill.PromptTruncated {
		t.Fatalf("expected explicit prompt truncation metadata, got promptRunes=%d item=%+v", len([]rune(skill.Prompt)), skill)
	}
	if strings.Contains(skill.Prompt, "skill_search truncated") {
		t.Fatalf("expected prompt without prose suffix, got %q", skill.Prompt)
	}
	if skill.SourcePath != "/workspace/skills/office/SKILL.md" {
		t.Fatalf("expected stable virtual source path, got %q", skill.SourcePath)
	}
}

func TestSkillSearchNameModeGivesAPluginSkillItsOwnPath(t *testing.T) {
	t.Setenv("BLUECLAW_PLUGIN_SKILLS_PATH", "/opt/internkim/plugins")
	pluginSkillPath := "/opt/internkim/plugins/scheduling-kit/skills/meeting-link/SKILL.md"
	toolSet := canonicalSkillSearchToolSet([]agentcontract.SkillInstruction{{
		Name:        "scheduling-kit:meeting-link",
		Description: "Shares a video meeting link.",
		Prompt:      "Plugin body.",
		Source:      agentcontract.InstructionSource{Path: pluginSkillPath},
	}})

	result := invokeSkillSearch(t, toolSet, json.RawMessage(`{"name":"scheduling-kit:meeting-link"}`))

	if len(result.Skills) != 1 || result.Skills[0].SourcePath != pluginSkillPath {
		t.Fatalf("expected the plugin skill at %s, got %+v", pluginSkillPath, result.Skills)
	}
}

func TestSkillSearchLoadsOnlyCurrentRequestersLearnedSkills(t *testing.T) {
	var requestedAudience string
	toolCatalogBuilder := NewToolCatalogBuilder()
	toolCatalogBuilder.UseInstructionBundleLoader(func() agentcontract.InstructionBundle {
		return agentcontract.InstructionBundle{Skills: []agentcontract.SkillInstruction{{Name: "installed", Description: "Installed skill", Prompt: "Installed instructions."}}}
	})
	toolCatalogBuilder.UseLearnedSkillLoader(func(audience string) []learning.Skill {
		requestedAudience = audience
		if audience != "person:person-1" {
			return []learning.Skill{{ID: "person-2-secret", Audience: audience, Description: "wrong audience", Instruction: "secret", Status: "active"}}
		}
		return []learning.Skill{
			{ID: "learned-procedure", Audience: audience, Version: 2, Description: "Learned procedure", Instruction: "Version two instructions.", Status: "active", Verification: learning.VerificationRehearsed},
			{ID: "never-rehearsed", Audience: audience, Version: 1, Description: "Reviewed before rehearsal existed", Instruction: "Unverified instructions.", Status: "active", Verification: "evidence-reviewed"},
		}
	})
	toolSet := toolCatalogBuilder.BuildToolSet(ToolCatalogRequest{ProfileName: "default", RequesterPersonID: "person-1"})
	result := invokeSkillSearch(t, toolSet, json.RawMessage(`{"name":"learned/learned-procedure"}`))
	if requestedAudience != "person:person-1" {
		t.Fatalf("loader audience = %q", requestedAudience)
	}
	if result.Skills[0].Prompt != "Version two instructions." || result.Skills[0].SourcePath != "learned://person:person-1/learned-procedure/SKILL.md" {
		t.Fatalf("unexpected learned skill result: %+v", result.Skills)
	}
	for _, listed := range invokeSkillSearch(t, toolSet, json.RawMessage(`{}`)).Skills {
		if listed.Name == "learned/person-2-secret" {
			t.Fatal("another person's learned skill was exposed")
		}
	}
	if unrehearsed, _ := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{ToolName: toolcontract.SkillSearchToolName, Input: json.RawMessage(`{"name":"learned/never-rehearsed"}`)}); !unrehearsed.Failed() {
		t.Fatal("a learned skill that never passed a rehearsal was offered through skill_search")
	}
}

func TestSkillSearchRejectsMalformedInputs(t *testing.T) {
	testCases := []json.RawMessage{
		json.RawMessage(`{"name":"   "}`),
		json.RawMessage(`{"name":"mail","limit":1}`),
		json.RawMessage(`{"queries":[{"description":"mail"}]}`),
	}
	for _, input := range testCases {
		t.Run(string(input), func(t *testing.T) {
			toolSet := canonicalSkillSearchToolSet(nil)

			result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{
				ToolName: toolcontract.SkillSearchToolName,
				Input:    input,
			})

			if errorValue != nil {
				t.Fatal(errorValue)
			}
			if !result.Failed() || result.FailureStage() != "tool_input_schema" {
				t.Fatalf("expected strict input rejection, got %+v", result)
			}
		})
	}
}

func TestSkillSearchFiltersUnavailableToolReferencesBeforeEveryMode(t *testing.T) {
	instructions := []agentcontract.SkillInstruction{
		{Name: "available", Description: "Available skill.", ToolReferences: []string{"read"}},
		{Name: "unavailable", Description: "Unavailable skill.", ToolReferences: []string{"missing.tool"}},
	}
	toolSet := canonicalSkillSearchToolSet(instructions)

	listResult := invokeSkillSearch(t, toolSet, json.RawMessage(`{}`))
	if len(listResult.Skills) != 1 || listResult.Skills[0].Name != "available" {
		t.Fatalf("expected unavailable skill filtered from list, got %+v", listResult)
	}

	result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{
		ToolName: toolcontract.SkillSearchToolName,
		Input:    json.RawMessage(`{"name":"unavailable"}`),
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !result.Failed() || result.FailureCode() != toolcontract.FailureCodes.NotFound.String() {
		t.Fatalf("expected unavailable exact lookup to fail closed, got %+v", result)
	}
}

func TestSkillSearchNameModeRejectsCaseInsensitiveNameCollision(t *testing.T) {
	toolSet := canonicalSkillSearchToolSet([]agentcontract.SkillInstruction{
		{Name: "mail", Description: "First."},
		{Name: "MAIL", Description: "Second."},
	})

	result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{
		ToolName: toolcontract.SkillSearchToolName,
		Input:    json.RawMessage(`{"name":"Mail"}`),
	})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !result.Failed() || result.FailureCode() != toolcontract.FailureCodes.NotFound.String() {
		t.Fatalf("expected ambiguous exact name to fail closed, got %+v", result)
	}
}

func TestSkillSearchResultContractRejectsMalformedOutput(t *testing.T) {
	testCases := []json.RawMessage{
		json.RawMessage(`{"mode":"list","skills":null}`),
		json.RawMessage(`{"mode":"name","skills":[{"name":"mail","description":"Mail","toolReferences":[]}]}`),
		json.RawMessage(`{"mode":"list","skills":[{"name":"mail","description":"Mail","toolReferences":[],"prompt":"private"}]}`),
	}
	for _, document := range testCases {
		t.Run(string(document), func(t *testing.T) {
			handlerToolSet := toolcontract.NewToolSet(nil)
			handlerToolSet.RegisterTool(toolcontract.ToolDefinition{
				Name:        toolcontract.SkillSearchToolName,
				Description: "Search available skills.",
				InputSchema: skillSearchInputSchema,
			}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
				return toolcontract.ToolSuccessData(string(document), document), nil
			})
			toolSet := toolcontract.NewToolSet([]string{toolcontract.SkillSearchToolName})
			if errorValue := toolSet.RegisterProvider(context.Background(), kernelToolProvider{handlerToolSet: handlerToolSet}); errorValue != nil {
				t.Fatal(errorValue)
			}

			result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{
				ToolName: toolcontract.SkillSearchToolName,
				Input:    json.RawMessage(`{}`),
			})

			if errorValue != nil {
				t.Fatal(errorValue)
			}
			if !result.Failed() || result.FailureStage() != "tool_result_contract" {
				t.Fatalf("expected malformed skill result rejection, got %+v", result)
			}
		})
	}
}

func canonicalSkillSearchToolSet(instructions []agentcontract.SkillInstruction) *toolcontract.ToolSet {
	toolCatalogBuilder := NewToolCatalogBuilder()
	toolCatalogBuilder.UseInstructionBundleLoader(func() agentcontract.InstructionBundle {
		return agentcontract.InstructionBundle{Skills: instructions}
	})
	return toolCatalogBuilder.BuildToolSet(ToolCatalogRequest{ProfileName: "default"})
}

func invokeSkillSearch(t *testing.T, toolSet *toolcontract.ToolSet, input json.RawMessage) skillSearchToolOutput {
	t.Helper()
	result, errorValue := toolSet.Invoke(context.Background(), toolcontract.ToolInvocation{
		ToolName: toolcontract.SkillSearchToolName,
		Input:    input,
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if result.Failed() {
		t.Fatalf("expected skill search success, got %+v", result)
	}
	var output skillSearchToolOutput
	if errorValue := json.Unmarshal(result.Output.Data, &output); errorValue != nil {
		t.Fatal(errorValue)
	}
	return output
}
