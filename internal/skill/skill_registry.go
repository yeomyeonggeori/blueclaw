package skill

import (
	"math"
	"os"
	"path/filepath"
	"sync"
)

type SkillRegistry struct {
	mutex           sync.Mutex
	documentsByRoot map[string]map[string]skillDocument
}

type skillDocument struct {
	directoryPath string
	information   os.FileInfo
	lineCount     int
	bundle        SkillBundle
}

func NewSkillRegistry() *SkillRegistry {
	return &SkillRegistry{documentsByRoot: map[string]map[string]skillDocument{}}
}

func (skillRegistry *SkillRegistry) DiscoverSkill(rootPath string) ([]SkillBundle, error) {
	documents, errorValue := skillRegistry.documentsUnder(rootPath, math.MaxInt64)
	if errorValue != nil {
		return nil, errorValue
	}
	skillBundles := make([]SkillBundle, 0, len(documents))
	for _, document := range documents {
		skillBundles = append(skillBundles, document.bundle)
	}
	return skillBundles, nil
}

func (skillRegistry *SkillRegistry) documentsUnder(rootPath string, byteLimit int64) ([]skillDocument, error) {
	directoryPaths, errorValue := directoriesIn(rootPath)
	if errorValue != nil {
		return nil, errorValue
	}
	skillRegistry.mutex.Lock()
	defer skillRegistry.mutex.Unlock()
	documents := make([]skillDocument, 0, len(directoryPaths))
	documentByDirectory := make(map[string]skillDocument, len(directoryPaths))
	for _, directoryPath := range directoryPaths {
		document, errorValue := readUnlessUnchanged(directoryPath, skillRegistry.documentsByRoot[rootPath][directoryPath], byteLimit)
		if errorValue != nil {
			continue
		}
		documents = append(documents, document)
		documentByDirectory[directoryPath] = document
	}
	skillRegistry.documentsByRoot[rootPath] = documentByDirectory
	return documents, nil
}

func directoriesIn(rootPath string) ([]string, error) {
	entries, errorValue := os.ReadDir(rootPath)
	if errorValue != nil {
		return nil, errorValue
	}
	directoryPaths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			directoryPaths = append(directoryPaths, filepath.Join(rootPath, entry.Name()))
		}
	}
	return directoryPaths, nil
}

func readUnlessUnchanged(directoryPath string, known skillDocument, byteLimit int64) (skillDocument, error) {
	documentPath := filepath.Join(directoryPath, documentFileName)
	information, errorValue := os.Stat(documentPath)
	if errorValue != nil {
		return skillDocument{}, errorValue
	}
	if !information.Mode().IsRegular() {
		return skillDocument{}, os.ErrInvalid
	}
	if known.isUnchanged(information) {
		return known, nil
	}
	read := skillDocument{directoryPath: directoryPath, information: information}
	if information.Size() > byteLimit {
		return read, nil
	}
	content, errorValue := os.ReadFile(documentPath)
	if errorValue != nil {
		return skillDocument{}, errorValue
	}
	read.lineCount = documentLineCount(string(content))
	read.bundle = bundleFromDocument(directoryPath, string(content))
	return read, nil
}

func (known skillDocument) isUnchanged(information os.FileInfo) bool {
	return known.information != nil &&
		os.SameFile(known.information, information) &&
		known.information.Size() == information.Size() &&
		known.information.ModTime().Equal(information.ModTime())
}
