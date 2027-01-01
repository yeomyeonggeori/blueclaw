package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePluginSkill(t *testing.T, pluginsRootPath string, pluginName string, skillDirectoryName string, document string) {
	t.Helper()
	skillDirectoryPath := filepath.Join(pluginsRootPath, pluginName, "skills", skillDirectoryName)
	if errorValue := os.MkdirAll(skillDirectoryPath, 0o755); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := os.WriteFile(filepath.Join(skillDirectoryPath, "SKILL.md"), []byte(document), 0o644); errorValue != nil {
		t.Fatal(errorValue)
	}
}

func pluginSkillDocument(skillName string, body string) string {
	return "---\nname: " + skillName + "\ndescription: Shares a video meeting link.\n---\n" + body
}

func bundleNames(bundles []SkillBundle) []string {
	names := []string{}
	for _, bundle := range bundles {
		names = append(names, bundle.Name)
	}
	return names
}

func TestAPluginSkillIsNamedForThePluginThatShipsIt(t *testing.T) {
	pluginsRootPath := t.TempDir()
	writePluginSkill(t, pluginsRootPath, "scheduling-kit", "meeting-link", pluginSkillDocument("meeting-link", "Body."))
	writePluginSkill(t, pluginsRootPath, "video-kit", "meeting-link", pluginSkillDocument("meeting-link", "Body."))
	if errorValue := os.WriteFile(filepath.Join(pluginsRootPath, "scheduling-kit", "plugin.json"), []byte("{}"), 0o644); errorValue != nil {
		t.Fatal(errorValue)
	}

	discovered := NewSkillRegistry().DiscoverPluginSkills(pluginsRootPath)

	names := bundleNames(discovered.Bundles)
	if strings.Join(names, ",") != "scheduling-kit:meeting-link,video-kit:meeting-link" {
		t.Fatalf("expected one skill per plugin, each under its plugin's name, got %v", names)
	}
	expectedDirectoryPath := filepath.Join(pluginsRootPath, "scheduling-kit", "skills", "meeting-link")
	if discovered.Bundles[0].DirectoryPath != expectedDirectoryPath || discovered.Bundles[0].Instruction != "Body." {
		t.Fatalf("expected the skill read from %s, got %+v", expectedDirectoryPath, discovered.Bundles[0])
	}
	if len(discovered.Oversized) != 0 {
		t.Fatalf("nothing here is over the budget, got %+v", discovered.Oversized)
	}
}

func TestAPluginSkillOverTheDocumentBudgetIsRefusedWhole(t *testing.T) {
	pluginsRootPath := t.TempDir()
	atTheByteLimit := pluginSkillDocument("bytes-at-limit", "")
	atTheByteLimit += strings.Repeat("a", maximumDocumentBytes-len(atTheByteLimit))
	writePluginSkill(t, pluginsRootPath, "scheduling-kit", "bytes-at-limit", atTheByteLimit)
	writePluginSkill(t, pluginsRootPath, "scheduling-kit", "bytes-over-limit", atTheByteLimit+"a")
	writePluginSkill(t, pluginsRootPath, "scheduling-kit", "lines-over-limit", pluginSkillDocument("lines-over-limit", strings.Repeat("line\n", maximumDocumentLines)))

	discovered := NewSkillRegistry().DiscoverPluginSkills(pluginsRootPath)

	if strings.Join(bundleNames(discovered.Bundles), ",") != "scheduling-kit:bytes-at-limit" {
		t.Fatalf("expected only the skill within the budget, got %v", bundleNames(discovered.Bundles))
	}
	if len(discovered.Oversized) != 2 {
		t.Fatalf("expected both oversized skills refused, got %+v", discovered.Oversized)
	}
	expectedReasons := map[string]string{
		"scheduling-kit:bytes-over-limit": "15001 bytes, over the 15000 byte limit",
		"scheduling-kit:lines-over-limit": "304 lines, over the 300 line limit",
	}
	for _, oversized := range discovered.Oversized {
		if oversized.OversizedDocument != expectedReasons[oversized.Name] {
			t.Fatalf("expected %s refused with %q, got %q", oversized.Name, expectedReasons[oversized.Name], oversized.OversizedDocument)
		}
		if oversized.Path == "" {
			t.Fatalf("the refusal must say where the skill was read from, got %+v", oversized)
		}
	}
}

func TestNoPluginRootMeansNoPluginSkills(t *testing.T) {
	discovered := NewSkillRegistry().DiscoverPluginSkills("")

	if len(discovered.Bundles) != 0 || len(discovered.Oversized) != 0 {
		t.Fatalf("expected nothing without a plugin root, got %+v", discovered)
	}
}
