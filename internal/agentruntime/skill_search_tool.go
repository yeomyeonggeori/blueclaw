package agentruntime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/yeomyeonggeori/blueclaw/internal/learning"
	"github.com/yeomyeonggeori/blueclaw/internal/skill"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	skillSearchModeList = "list"
	skillSearchModeName = "name"
)

const maximumSkillListByteCount = 30000

var skillSearchInputSchema = json.RawMessage(`{
	"type":"object",
	"properties":{
		"name":{"type":"string","pattern":"\\S","description":"The exact name of one skill to read in full. Leave it out to list the skills."}
	},
	"additionalProperties":false
}`)

var skillSearchResultSchema = json.RawMessage(`{
	"type":"object",
	"properties":{
		"mode":{"type":"string","enum":["list","name"]},
		"omittedSkillCount":{"type":"integer","minimum":1},
		"skills":{
			"type":"array",
			"items":{
				"type":"object",
				"properties":{
					"name":{"type":"string","pattern":"\\S"},
					"description":{"type":"string"},
					"toolReferences":{"type":"array","items":{"type":"string","pattern":"\\S"},"uniqueItems":true},
					"prompt":{"type":"string"},
					"sourcePath":{"type":"string","pattern":"\\S"},
					"promptTruncated":{"type":"boolean"}
				},
				"required":["name","description","toolReferences"],
				"additionalProperties":false
			}
		}
	},
	"required":["mode","skills"],
	"additionalProperties":false,
	"allOf":[
		{
			"if":{"properties":{"mode":{"const":"name"}},"required":["mode"]},
			"then":{
				"properties":{
					"skills":{
						"minItems":1,
						"maxItems":1,
						"items":{"required":["prompt","sourcePath","promptTruncated"]}
					}
				}
			}
		},
		{
			"if":{"properties":{"mode":{"const":"list"}},"required":["mode"]},
			"then":{
				"properties":{
					"skills":{
						"items":{
							"not":{
								"anyOf":[
									{"required":["prompt"]},
									{"required":["sourcePath"]},
									{"required":["promptTruncated"]}
								]
							}
						}
					}
				}
			}
		}
	]
}`)

type skillSearchToolInput struct {
	Name string `json:"name"`
}

type skillSearchToolOutput struct {
	Mode              string                  `json:"mode"`
	Skills            []skillSearchResultItem `json:"skills"`
	OmittedSkillCount int                     `json:"omittedSkillCount,omitempty"`
}

type skillSearchResultItem struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	ToolReferences  []string `json:"toolReferences"`
	Prompt          string   `json:"prompt,omitempty"`
	SourcePath      string   `json:"sourcePath,omitempty"`
	PromptTruncated *bool    `json:"promptTruncated,omitempty"`
}

func (toolCatalogBuilder *ToolCatalogBuilder) registerSkillSearchTool(toolRegistry *toolcontract.ToolSet, handlerContext toolHandlerContext, availableToolSet *toolcontract.ToolSet) {
	if toolCatalogBuilder.instructionBundleLoader == nil {
		return
	}
	toolcontract.RegisterToolFunction(toolRegistry, toolcontract.ToolFunction[skillSearchToolInput, toolcontract.ToolResult]{
		Definition: toolcontract.ToolDefinition{
			Name:        toolcontract.SkillSearchToolName,
			Description: "Read the skills this workspace has: instructions for a kind of work. Call with no name to list the skills with what each is for; omittedSkillCount says how many more there are than one list holds, and equip finds the one a need calls for among all of them. Call with a name to read that skill in full.",
			InputSchema: skillSearchInputSchema,
		},
		Handler: func(_ context.Context, input skillSearchToolInput) (toolcontract.ToolResult, error) {
			return toolCatalogBuilder.searchSkills(input, handlerContext, availableToolSet), nil
		},
		Result: toolcontract.IdentityToolResult,
	})
}

func (toolCatalogBuilder *ToolCatalogBuilder) searchSkills(input skillSearchToolInput, handlerContext toolHandlerContext, availableToolSet *toolcontract.ToolSet) toolcontract.ToolResult {
	reachableSkills := skillsReachableWith(availableToolSet, toolCatalogBuilder.skillsFor(handlerContext.request))
	if strings.TrimSpace(input.Name) != "" {
		return skillSearchNameResult(reachableSkills, input.Name)
	}
	return successfulSkillSearchResult(listSkillSearchResult(reachableSkills))
}

func skillsReachableWith(toolSet *toolcontract.ToolSet, skillInstructions []agentcontract.SkillInstruction) []agentcontract.SkillInstruction {
	reachableSkills := []agentcontract.SkillInstruction{}
	for _, skillInstruction := range skillInstructions {
		if skillInstruction.IsReachableWith(toolSet) {
			reachableSkills = append(reachableSkills, skillInstruction)
		}
	}
	return reachableSkills
}

func (toolCatalogBuilder *ToolCatalogBuilder) learnedSkillsFor(request ToolCatalogRequest) []learning.Skill {
	if request.Rehearsal != nil {
		return offeredSkills(request.Rehearsal.LearnedSkills)
	}
	if toolCatalogBuilder.learnedSkillLoader == nil || strings.TrimSpace(request.RequesterPersonID) == "" {
		return nil
	}
	return offeredSkills(toolCatalogBuilder.learnedSkillLoader(learningAudiencePersonPrefix + strings.TrimSpace(request.RequesterPersonID)))
}

func offeredSkills(skills []learning.Skill) []learning.Skill {
	offered := []learning.Skill{}
	for _, learnedSkill := range skills {
		if learnedSkill.State() == learning.StateOffered {
			offered = append(offered, learnedSkill)
		}
	}
	return offered
}

const learnedSkillNamePrefix = "learned/"

func learnedSkillInstructions(skills []learning.Skill) []agentcontract.SkillInstruction {
	instructions := make([]agentcontract.SkillInstruction, 0, len(skills))
	for _, learnedSkill := range skills {
		parsed, errorValue := skill.ParseDocument(learnedSkill.Instruction)
		if errorValue != nil {
			continue
		}
		instruction := strings.TrimSpace(parsed.Instruction)
		if learnedSkill.Status != "active" || strings.TrimSpace(learnedSkill.ID) == "" || instruction == "" {
			continue
		}
		digest := sha256.Sum256([]byte(instruction))
		instructions = append(instructions, agentcontract.SkillInstruction{
			Name:        learnedSkillNamePrefix + learnedSkill.ID,
			Description: firstNonEmptyString(strings.TrimSpace(learnedSkill.Description), strings.TrimSpace(parsed.Description)),
			Prompt:      instruction,
			Source: agentcontract.InstructionSource{
				Path:      "learned://" + learnedSkill.Audience + "/" + learnedSkill.ID + "/SKILL.md",
				SkillName: learnedSkillNamePrefix + learnedSkill.ID,
				ByteSize:  len([]byte(instruction)),
				SHA256:    fmt.Sprintf("%x", digest),
			},
		})
	}
	return instructions
}

func mergeLearnedSkillInstructions(installed, learned []agentcontract.SkillInstruction) []agentcontract.SkillInstruction {
	merged := append([]agentcontract.SkillInstruction{}, installed...)
	isMerged := map[string]bool{}
	for _, installedInstruction := range installed {
		isMerged[foldedSkillName(installedInstruction)] = true
	}
	for _, learnedInstruction := range learned {
		if name := foldedSkillName(learnedInstruction); !isMerged[name] {
			isMerged[name] = true
			merged = append(merged, learnedInstruction)
		}
	}
	return merged
}

func foldedSkillName(skillInstruction agentcontract.SkillInstruction) string {
	return strings.ToLower(strings.TrimSpace(skillInstruction.Name))
}

func listSkillSearchResult(skillInstructions []agentcontract.SkillInstruction) skillSearchToolOutput {
	items := []skillSearchResultItem{}
	byteCount := 0
	for _, skillInstruction := range skillInstructions {
		item := publicSkillSearchItem(skillInstruction)
		byteCount += len(MarshalBody(item))
		if byteCount > maximumSkillListByteCount {
			break
		}
		items = append(items, item)
	}
	return skillSearchToolOutput{Mode: skillSearchModeList, Skills: items, OmittedSkillCount: len(skillInstructions) - len(items)}
}

func skillSearchNameResult(skillInstructions []agentcontract.SkillInstruction, name string) toolcontract.ToolResult {
	skillInstruction, isFound := findSkillInstructionByName(skillInstructions, name)
	if !isFound {
		return toolcontract.ToolFailureResult(toolcontract.FailureNotFound, toolcontract.FailureCodes.NotFound, "skill_search", "visible skill was not found")
	}
	prompt, isTruncated := truncateSkillSearchPrompt(skillInstruction.Prompt)
	item := publicSkillSearchItem(skillInstruction)
	item.Prompt = prompt
	item.SourcePath = stableSkillSourcePath(skillInstruction)
	item.PromptTruncated = booleanPointer(isTruncated)
	return successfulSkillSearchResult(skillSearchToolOutput{Mode: skillSearchModeName, Skills: []skillSearchResultItem{item}})
}

func publicSkillSearchItem(skillInstruction agentcontract.SkillInstruction) skillSearchResultItem {
	return skillSearchResultItem{
		Name:           strings.TrimSpace(skillInstruction.Name),
		Description:    strings.TrimSpace(skillInstruction.Description),
		ToolReferences: normalizedSkillToolReferences(skillInstruction.ToolReferences),
	}
}

func normalizedSkillToolReferences(toolReferences []string) []string {
	normalizedReferences := []string{}
	seenReferences := map[string]bool{}
	for _, toolReference := range toolReferences {
		normalizedReference := strings.TrimSpace(toolReference)
		if normalizedReference == "" || seenReferences[normalizedReference] {
			continue
		}
		seenReferences[normalizedReference] = true
		normalizedReferences = append(normalizedReferences, normalizedReference)
	}
	return normalizedReferences
}

func findSkillInstructionByName(skillInstructions []agentcontract.SkillInstruction, name string) (agentcontract.SkillInstruction, bool) {
	trimmedName := strings.TrimSpace(name)
	var matchedInstruction agentcontract.SkillInstruction
	isFound := false
	for _, skillInstruction := range skillInstructions {
		if !strings.EqualFold(strings.TrimSpace(skillInstruction.Name), trimmedName) {
			continue
		}
		if isFound {
			return agentcontract.SkillInstruction{}, false
		}
		matchedInstruction = skillInstruction
		isFound = true
	}
	return matchedInstruction, isFound
}

func truncateSkillSearchPrompt(prompt string) (string, bool) {
	characters := []rune(prompt)
	if len(characters) <= maximumSkillSearchPromptLength {
		return prompt, false
	}
	return string(characters[:maximumSkillSearchPromptLength]), true
}

func stableSkillSourcePath(skillInstruction agentcontract.SkillInstruction) string {
	skillName := strings.TrimSpace(skillInstruction.Name)
	sourcePath := "/" + strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(skillInstruction.Source.Path), "\\", "/"), "/")
	if strings.HasPrefix(sourcePath, "/learned://") {
		return sourcePath[1:]
	}
	if strings.Contains(sourcePath, "/.agents/skills/") {
		return "/workspace/.agents/skills/" + skillName + "/SKILL.md"
	}
	if isPluginSkillSourcePath(skillInstruction.Source.Path) {
		return filepath.Clean(skillInstruction.Source.Path)
	}
	return "/workspace/skills/" + skillName + "/SKILL.md"
}

func isPluginSkillSourcePath(sourcePath string) bool {
	pluginSkillRootPath := PluginSkillRootPath()
	return pluginSkillRootPath != "" && strings.HasPrefix(filepath.Clean(sourcePath), filepath.Clean(pluginSkillRootPath)+string(filepath.Separator))
}

func successfulSkillSearchResult(output skillSearchToolOutput) toolcontract.ToolResult {
	document := json.RawMessage(MarshalBody(output))
	return toolcontract.ToolSuccessData(string(document), document)
}

func booleanPointer(value bool) *bool {
	return &value
}
