package skill

import (
	"path/filepath"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type ToolReference string

type SkillBundle struct {
	Name                         string          `json:"name"`
	Description                  string          `json:"description,omitempty"`
	ToolReferences               []ToolReference `json:"toolReferences,omitempty"`
	RequiredEnvironmentVariables []string        `json:"requiredEnvironmentVariables,omitempty"`
	RequiredAnyFilePaths         []string        `json:"requiredAnyFilePaths,omitempty"`
	DeliveryCheck                string          `json:"deliveryCheck,omitempty"`
	Instruction                  string          `json:"instruction"`
	DirectoryPath                string          `json:"directoryPath"`
	ByteSize                     int             `json:"byteSize"`
	SHA256                       string          `json:"sha256"`
}

func (skillBundle SkillBundle) SkillInstruction() agentcontract.SkillInstruction {
	return agentcontract.SkillInstruction{
		Name:           skillBundle.Name,
		Description:    skillBundle.Description,
		Prompt:         strings.TrimSpace((SkillPromptBuilder{}).BuildSkillPrompt([]SkillBundle{skillBundle})),
		ToolReferences: skillBundle.ReferencedToolNames(),
		Source: agentcontract.InstructionSource{
			Path:      skillBundle.DocumentPath(),
			SkillName: skillBundle.Name,
			ByteSize:  skillBundle.ByteSize,
			SHA256:    skillBundle.SHA256,
		},
	}
}

func (skillBundle SkillBundle) DocumentPath() string {
	return filepath.Join(skillBundle.DirectoryPath, documentFileName)
}

func (skillBundle SkillBundle) ReferencedToolNames() []string {
	toolNames := make([]string, 0, len(skillBundle.ToolReferences))
	for _, toolReference := range skillBundle.ToolReferences {
		toolNames = append(toolNames, string(toolReference))
	}
	return toolNames
}
