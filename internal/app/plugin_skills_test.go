package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/config"
	"github.com/yeomyeonggeori/blueclaw/internal/skill"
)

func writeSkillDocument(t *testing.T, skillDirectoryPath string, document string) {
	t.Helper()
	if errorValue := os.MkdirAll(skillDirectoryPath, 0o755); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := os.WriteFile(filepath.Join(skillDirectoryPath, "SKILL.md"), []byte(document), 0o644); errorValue != nil {
		t.Fatal(errorValue)
	}
}

func TestPluginSkillsJoinTheBundledSkillsUnderTheirPluginsName(t *testing.T) {
	bundledSkillsPath := t.TempDir()
	pluginSkillsPath := t.TempDir()
	writeSkillDocument(t, filepath.Join(bundledSkillsPath, "calendar"), "---\nname: calendar\ndescription: Reads and writes the workspace calendar.\n---\nBundled body.\n")
	writeSkillDocument(t, filepath.Join(pluginSkillsPath, "scheduling-kit", "skills", "calendar"), "---\nname: calendar\ndescription: Books a video meeting and shares its link.\n---\nPlugin body.\n")
	writeSkillDocument(t, filepath.Join(pluginSkillsPath, "scheduling-kit", "skills", "handbook"), "---\nname: handbook\ndescription: Too long to offer.\n---\n"+strings.Repeat("line\n", 400))
	t.Setenv("BLUECLAW_BUNDLED_SKILLS_PATH", bundledSkillsPath)
	t.Setenv("BLUECLAW_PLUGIN_SKILLS_PATH", pluginSkillsPath)
	runtimeConfiguration := config.RuntimeConfiguration{}
	runtimeConfiguration.Terminal.WorkspaceRootPath = t.TempDir()

	instructions := loadAgentInstructions(runtimeConfiguration, skill.NewSkillRegistry())

	names := skillNames(instructions)
	if !slices.Contains(names, "calendar") || !slices.Contains(names, "scheduling-kit:calendar") {
		t.Fatalf("expected the bundled calendar and the plugin's own beside it, got %v", names)
	}
	if slices.Contains(names, "scheduling-kit:handbook") {
		t.Fatal("an oversized plugin skill was offered to the agent")
	}
	for _, skillInstruction := range instructions.Bundle.Skills {
		if skillInstruction.Name == "scheduling-kit:calendar" && !strings.Contains(skillInstruction.Prompt, "Plugin body.") {
			t.Fatalf("expected the plugin skill's own body, got %q", skillInstruction.Prompt)
		}
	}
	if len(instructions.UnavailableSkills) != 1 || instructions.UnavailableSkills[0].Name != "scheduling-kit:handbook" {
		t.Fatalf("expected the oversized skill listed as unavailable, got %+v", instructions.UnavailableSkills)
	}
	if instructions.UnavailableSkills[0].OversizedDocument != "404 lines, over the 300 line limit" {
		t.Fatalf("the refusal must say how far over the limit it is, got %q", instructions.UnavailableSkills[0].OversizedDocument)
	}
}

func TestTheHostLeavesASkillsToolsForTheSessionToJudge(t *testing.T) {
	pluginSkillsPath := t.TempDir()
	writeSkillDocument(t, filepath.Join(pluginSkillsPath, "scheduling-kit", "skills", "meeting"), "---\nname: meeting\ndescription: Books a video meeting.\nmetadata:\n  kim.intern.tool-references: \"calendar__create_event\"\n---\nBody.\n")
	t.Setenv("BLUECLAW_BUNDLED_SKILLS_PATH", t.TempDir())
	t.Setenv("BLUECLAW_PLUGIN_SKILLS_PATH", pluginSkillsPath)
	runtimeConfiguration := config.RuntimeConfiguration{}
	runtimeConfiguration.Terminal.WorkspaceRootPath = t.TempDir()

	instructions := loadAgentInstructions(runtimeConfiguration, skill.NewSkillRegistry())

	if !slices.Contains(skillNames(instructions), "scheduling-kit:meeting") || len(instructions.UnavailableSkills) != 0 {
		t.Fatalf("a tool only a session carries kept its skill from every session, offered %v and set aside %+v", skillNames(instructions), instructions.UnavailableSkills)
	}
}
