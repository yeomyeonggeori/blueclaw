//go:build appliance && llmeval && !nobundledharness

package e2e

import (
	"os"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/agentruntime"
	"github.com/yeomyeonggeori/blueclaw/internal/mcp"
	"github.com/yeomyeonggeori/blueclaw/internal/skill"
)

func officeExampleSkillName() string {
	return firstNonEmptyTestString(strings.TrimSpace(os.Getenv("OFFICE_EXAMPLE_SKILL")), "office")
}

func officeExampleSkillDirectories() []string {
	directories := []string{}
	for _, skillName := range []string{officeExampleSkillName(), "direct-message", "messages"} {
		if directory := findScenarioSkillDirectory(skillName); directory != "" {
			directories = append(directories, directory)
		}
	}
	return directories
}

func officeExampleRecordToolNames(t *testing.T) []string {
	t.Helper()
	bundle, errorValue := skill.SkillLoader{}.LoadSkillBundle(findScenarioSkillDirectory(officeExampleSkillName()))
	if errorValue != nil {
		t.Fatalf("%s must hold the %s skill: %v", ScenarioSkillRootsVariable, officeExampleSkillName(), errorValue)
	}
	names := []string{officeExampleCompanyInfoTool}
	for _, name := range bundle.ReferencedToolNames() {
		if !slices.Contains(agentruntime.KernelToolNames(), name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func officeExampleRecordTool(t *testing.T, toolName string) *sdkmcp.Tool {
	t.Helper()
	descriptor := capabilityCatalogEntry(t, toolName)
	description, _ := descriptor["description"].(string)
	return &sdkmcp.Tool{
		Name:        toolName,
		Description: description,
		InputSchema: descriptor["inputSchema"],
		Meta:        sdkmcp.Meta{mcp.DescriptorMetaKey: descriptor},
	}
}

func unavailableRecordAnswer(toolName string) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		IsError: true,
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: toolName + " is out of reach: this example holds a company profile and no data room"}},
	}
}
