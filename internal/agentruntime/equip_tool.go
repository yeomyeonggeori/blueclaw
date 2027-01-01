package agentruntime

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

var equipInputSchema = json.RawMessage(`{
	"type":"object",
	"additionalProperties":false,
	"required":["need"],
	"properties":{
		"need":{"type":"string","description":"What you need to do, in your own words, such as \"move a deal to another stage\""}
	}
}`)

var equipResultSchema = json.RawMessage(`{
	"type":"object",
	"additionalProperties":false,
	"required":["selectedTools","selectedSkills"],
	"properties":{
		"selectedTools":{
			"type":"array",
			"items":{
				"type":"object",
				"additionalProperties":false,
				"required":["name","description"],
				"properties":{
					"name":{"type":"string"},
					"description":{"type":"string"}
				}
			}
		},
		"selectedSkills":{
			"type":"array",
			"items":{
				"type":"object",
				"additionalProperties":false,
				"required":["name","description"],
				"properties":{
					"name":{"type":"string"},
					"description":{"type":"string"}
				}
			}
		}
	}
}`)

type equipToolInput struct {
	Need string `json:"need"`
}

func (toolCatalogBuilder *ToolCatalogBuilder) registerEquipTool(toolRegistry *toolcontract.ToolSet, request ToolCatalogRequest, availableToolSet *toolcontract.ToolSet) {
	toolcontract.RegisterToolFunction(toolRegistry, toolcontract.ToolFunction[equipToolInput, toolcontract.ToolResult]{
		Definition: toolcontract.ToolDefinition{
			Name:        toolcontract.EquipToolName,
			Description: "Describe in one sentence what you need to do, and get back the tools that do it with a one-line description each, and the skills that guide it. The tools become callable on your next step, and each skill is written out for you to read. Say the need, not a name: you are not expected to know what anything is called.",
			InputSchema: equipInputSchema,
		},
		Handler: func(toolContext context.Context, input equipToolInput) (toolcontract.ToolResult, error) {
			return toolCatalogBuilder.equip(toolContext, input, request, availableToolSet)
		},
		Result: toolcontract.IdentityToolResult,
	})
}

func (toolCatalogBuilder *ToolCatalogBuilder) equip(toolContext context.Context, input equipToolInput, request ToolCatalogRequest, availableToolSet *toolcontract.ToolSet) (toolcontract.ToolResult, error) {
	if toolCatalogBuilder.toolSelector == nil {
		return toolcontract.ToolFailureResult(toolcontract.FailureDependencyUnavailable, toolcontract.FailureCodes.Unavailable, toolcontract.EquipToolName, "no tool selector is configured for this runtime"), nil
	}
	if strings.TrimSpace(input.Need) == "" {
		return toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, toolcontract.EquipToolName, "need must say what the tool has to do"), nil
	}
	callRecords := []agentcontract.LLMCallRecord{}
	equipped, errorValue := toolCatalogBuilder.toolSelector.Equip(toolContext, agentcontract.ToolSelectionNeed{
		Need:            input.Need,
		ToolSet:         availableToolSet,
		AvailableSkills: skillsReachableWith(availableToolSet, toolCatalogBuilder.skillsFor(request)),
		CallObserver:    func(record agentcontract.LLMCallRecord) { callRecords = append(callRecords, record) },
	})
	toolCatalogBuilder.appendSelectionCallRecords(toolContext, callRecords)
	if errorValue != nil {
		return toolcontract.ToolFailureResult(toolcontract.FailureDependencyUnavailable, toolcontract.FailureCodes.Unavailable, toolcontract.EquipToolName, "tool selection failed: "+errorValue.Error()), nil
	}
	return toolcontract.ToolSuccessData(equippedSummary(equipped), json.RawMessage(MarshalBody(equipped))), nil
}

func (toolCatalogBuilder *ToolCatalogBuilder) appendSelectionCallRecords(toolContext context.Context, records []agentcontract.LLMCallRecord) {
	taskRunID := toolcontract.TaskRunIDFromContext(toolContext)
	if taskRunID == "" || toolCatalogBuilder.taskRunService == nil {
		return
	}
	for _, record := range records {
		toolCatalogBuilder.taskRunService.AppendLLMCall(taskRunID, record)
	}
}

func equippedSummary(equipped agentcontract.EquippedTools) string {
	lines := []string{}
	if len(equipped.SelectedTools) > 0 {
		lines = append(lines, "Callable from your next step:")
		for _, selectedTool := range equipped.SelectedTools {
			lines = append(lines, "- "+selectedTool.Name+describedSuffix(selectedTool.Description))
		}
	}
	if len(equipped.SelectedSkills) > 0 {
		lines = append(lines, "Skills that guide this:")
		for _, selectedSkill := range equipped.SelectedSkills {
			lines = append(lines, "- "+selectedSkill.Name+describedSuffix(selectedSkill.Description))
		}
	}
	if len(lines) == 0 {
		return "No tool or skill in the catalog matches that need."
	}
	return strings.Join(lines, "\n")
}

func describedSuffix(description string) string {
	if strings.TrimSpace(description) == "" {
		return ""
	}
	return " — " + strings.TrimSpace(description)
}
