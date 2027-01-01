package skill

import (
	"fmt"
	"path/filepath"
	"strings"
)

const maximumDocumentBytes = 15000
const maximumDocumentLines = 300

type PluginSkills struct {
	Bundles   []SkillBundle
	Oversized []UnavailableSkill
}

func (skillRegistry *SkillRegistry) DiscoverPluginSkills(pluginsRootPath string) PluginSkills {
	discovered := PluginSkills{Bundles: []SkillBundle{}, Oversized: []UnavailableSkill{}}
	if strings.TrimSpace(pluginsRootPath) == "" {
		return discovered
	}
	pluginPaths, errorValue := directoriesIn(pluginsRootPath)
	if errorValue != nil {
		return discovered
	}
	for _, pluginPath := range pluginPaths {
		documents, errorValue := skillRegistry.documentsUnder(filepath.Join(pluginPath, "skills"), maximumDocumentBytes)
		if errorValue != nil {
			continue
		}
		for _, document := range documents {
			discovered = discovered.including(filepath.Base(pluginPath), document)
		}
	}
	return discovered
}

func (discovered PluginSkills) including(pluginName string, document skillDocument) PluginSkills {
	if excess := document.excess(); excess != "" {
		discovered.Oversized = append(discovered.Oversized, UnavailableSkill{
			Name:                        pluginSkillName(pluginName, filepath.Base(document.directoryPath)),
			Path:                        filepath.Join(document.directoryPath, documentFileName),
			MissingEnvironmentVariables: []string{},
			OversizedDocument:           excess,
		})
		return discovered
	}
	bundle := document.bundle
	bundle.Name = pluginSkillName(pluginName, bundle.Name)
	discovered.Bundles = append(discovered.Bundles, bundle)
	return discovered
}

func (document skillDocument) excess() string {
	if document.information.Size() > maximumDocumentBytes {
		return fmt.Sprintf("%d bytes, over the %d byte limit", document.information.Size(), maximumDocumentBytes)
	}
	if document.lineCount > maximumDocumentLines {
		return fmt.Sprintf("%d lines, over the %d line limit", document.lineCount, maximumDocumentLines)
	}
	return ""
}

func pluginSkillName(pluginName string, skillName string) string {
	return pluginName + ":" + skillName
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
