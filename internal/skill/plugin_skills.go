package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maximumDocumentBytes = 15000
const maximumDocumentLines = 300

type PluginSkills struct {
	Bundles   []SkillBundle
	Oversized []UnavailableSkill
}

func DiscoverPluginSkills(pluginsRootPath string) PluginSkills {
	discovered := PluginSkills{Bundles: []SkillBundle{}, Oversized: []UnavailableSkill{}}
	if strings.TrimSpace(pluginsRootPath) == "" {
		return discovered
	}
	pluginEntries, errorValue := os.ReadDir(pluginsRootPath)
	if errorValue != nil {
		return discovered
	}
	for _, pluginEntry := range pluginEntries {
		if !pluginEntry.IsDir() {
			continue
		}
		discovered = discovered.including(discoverSkillsOfPlugin(pluginEntry.Name(), filepath.Join(pluginsRootPath, pluginEntry.Name(), "skills")))
	}
	return discovered
}

func discoverSkillsOfPlugin(pluginName string, skillsRootPath string) PluginSkills {
	discovered := PluginSkills{Bundles: []SkillBundle{}, Oversized: []UnavailableSkill{}}
	skillEntries, errorValue := os.ReadDir(skillsRootPath)
	if errorValue != nil {
		return discovered
	}
	for _, skillEntry := range skillEntries {
		if !skillEntry.IsDir() {
			continue
		}
		discovered = discovered.including(loadPluginSkill(pluginName, filepath.Join(skillsRootPath, skillEntry.Name())))
	}
	return discovered
}

func loadPluginSkill(pluginName string, directoryPath string) PluginSkills {
	documentPath := filepath.Join(directoryPath, "SKILL.md")
	information, errorValue := os.Stat(documentPath)
	if errorValue != nil || !information.Mode().IsRegular() {
		return PluginSkills{}
	}
	if information.Size() > maximumDocumentBytes {
		return oversizedPluginSkill(pluginName, directoryPath, fmt.Sprintf("%d bytes, over the %d byte limit", information.Size(), maximumDocumentBytes))
	}
	document, errorValue := os.ReadFile(documentPath)
	if errorValue != nil {
		return PluginSkills{}
	}
	if lineCount := documentLineCount(string(document)); lineCount > maximumDocumentLines {
		return oversizedPluginSkill(pluginName, directoryPath, fmt.Sprintf("%d lines, over the %d line limit", lineCount, maximumDocumentLines))
	}
	bundle := bundleFromDocument(directoryPath, string(document))
	bundle.Name = pluginSkillName(pluginName, bundle.Name)
	return PluginSkills{Bundles: []SkillBundle{bundle}}
}

func oversizedPluginSkill(pluginName string, directoryPath string, excess string) PluginSkills {
	return PluginSkills{Oversized: []UnavailableSkill{{
		Name:                        pluginSkillName(pluginName, filepath.Base(directoryPath)),
		Path:                        filepath.Join(directoryPath, "SKILL.md"),
		MissingEnvironmentVariables: []string{},
		OversizedDocument:           excess,
	}}}
}

func pluginSkillName(pluginName string, skillName string) string {
	return pluginName + ":" + skillName
}

func (discovered PluginSkills) including(other PluginSkills) PluginSkills {
	return PluginSkills{
		Bundles:   append(discovered.Bundles, other.Bundles...),
		Oversized: append(discovered.Oversized, other.Oversized...),
	}
}

func documentLineCount(document string) int {
	if document == "" {
		return 0
	}
	lineCount := strings.Count(document, "\n")
	if !strings.HasSuffix(document, "\n") {
		lineCount++
	}
	return lineCount
}
