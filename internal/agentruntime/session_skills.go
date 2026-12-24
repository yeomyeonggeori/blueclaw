package agentruntime

import (
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type WithheldSkills struct {
	RequesterEmail          string
	MissingToolNamesBySkill map[string][]string
}

func (toolCatalogBuilder *ToolCatalogBuilder) UseWithheldSkillsReporter(reporter func(WithheldSkills)) {
	toolCatalogBuilder.withheldSkillsReporter = reporter
}

func (toolCatalogBuilder *ToolCatalogBuilder) skillsFor(request ToolCatalogRequest) []agentcontract.SkillInstruction {
	learnedSkills := learnedSkillInstructions(toolCatalogBuilder.learnedSkillsFor(request))
	return mergeLearnedSkillInstructions(toolCatalogBuilder.installedSkillsFor(request), learnedSkills)
}

func (toolCatalogBuilder *ToolCatalogBuilder) installedSkillsFor(request ToolCatalogRequest) []agentcontract.SkillInstruction {
	if toolCatalogBuilder.instructionBundleLoader == nil {
		return nil
	}
	offeredToolNames := toolCatalogBuilder.offeredToolNames(request)
	followableSkills := []agentcontract.SkillInstruction{}
	missingToolNamesBySkill := map[string][]string{}
	for _, skillInstruction := range toolCatalogBuilder.instructionBundleLoader().Skills {
		missingToolNames := toolNamesNotOffered(skillInstruction.ToolReferences, offeredToolNames)
		if len(missingToolNames) > 0 {
			missingToolNamesBySkill[skillInstruction.Name] = missingToolNames
			continue
		}
		followableSkills = append(followableSkills, skillInstruction)
	}
	toolCatalogBuilder.reportWithheldSkills(WithheldSkills{RequesterEmail: request.RequesterEmail, MissingToolNamesBySkill: missingToolNamesBySkill})
	return followableSkills
}

func (toolCatalogBuilder *ToolCatalogBuilder) offeredToolNames(request ToolCatalogRequest) []string {
	offeredToolNames := append(KernelToolNames(), LocalToolNames()...)
	descriptors := append(toolCatalogBuilder.capabilityToolDefinitions(), toolCatalogBuilder.discoveredRecordTools(request)...)
	for _, catalog := range request.ExternalCatalogs {
		descriptors = append(descriptors, toolCatalogBuilder.discoveredExternalTools(request, catalog)...)
	}
	for _, descriptor := range descriptors {
		offeredToolNames = append(offeredToolNames, modelNameOf(descriptor))
	}
	return offeredToolNames
}

func toolNamesNotOffered(toolNames []string, offeredToolNames []string) []string {
	missingToolNames := []string{}
	for _, toolName := range toolNames {
		if trimmedToolName := strings.TrimSpace(toolName); trimmedToolName != "" && !slices.Contains(offeredToolNames, trimmedToolName) {
			missingToolNames = append(missingToolNames, trimmedToolName)
		}
	}
	return missingToolNames
}

func (toolCatalogBuilder *ToolCatalogBuilder) reportWithheldSkills(withheldSkills WithheldSkills) {
	if toolCatalogBuilder.withheldSkillsReporter == nil || len(withheldSkills.MissingToolNamesBySkill) == 0 {
		return
	}
	toolCatalogBuilder.withheldSkillsReporter(withheldSkills)
}
