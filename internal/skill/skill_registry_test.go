package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSkillDocument(t *testing.T, rootPath string, skillName string, body string) string {
	t.Helper()
	directoryPath := filepath.Join(rootPath, skillName)
	if errorValue := os.MkdirAll(directoryPath, 0o755); errorValue != nil {
		t.Fatal(errorValue)
	}
	documentPath := filepath.Join(directoryPath, documentFileName)
	if errorValue := os.WriteFile(documentPath, []byte("---\nname: "+skillName+"\ndescription: about "+skillName+"\n---\n"+body), 0o644); errorValue != nil {
		t.Fatal(errorValue)
	}
	return documentPath
}

func bodiesUnder(t *testing.T, skillRegistry *SkillRegistry, rootPath string) string {
	t.Helper()
	bundles, errorValue := skillRegistry.DiscoverSkill(rootPath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	bodies := []string{}
	for _, bundle := range bundles {
		bodies = append(bodies, bundle.Name+"="+bundle.Instruction)
	}
	return strings.Join(bodies, ",")
}

func TestADocumentIsReadAgainOnlyWhenItChanged(t *testing.T) {
	rootPath := t.TempDir()
	documentPath := writeSkillDocument(t, rootPath, "office", "first")
	writtenAt := time.Now().Add(-time.Hour)
	skillRegistry := NewSkillRegistry()
	for _, step := range []struct {
		name     string
		change   func() error
		expected string
	}{
		{"read for the first time", func() error { return os.Chtimes(documentPath, writtenAt, writtenAt) }, "office=first"},
		{"not touched since", func() error { return os.Chmod(documentPath, 0o000) }, "office=first"},
		{"written over with as many bytes", func() error {
			if errorValue := os.Chmod(documentPath, 0o644); errorValue != nil {
				return errorValue
			}
			writeSkillDocument(t, rootPath, "office", "other")
			return nil
		}, "office=other"},
		{"replaced by a file of the same size and time", func() error {
			if errorValue := os.Chtimes(documentPath, writtenAt, writtenAt); errorValue != nil {
				return errorValue
			}
			bodiesUnder(t, skillRegistry, rootPath)
			replacement := writeSkillDocument(t, t.TempDir(), "office", "third")
			if errorValue := os.Chtimes(replacement, writtenAt, writtenAt); errorValue != nil {
				return errorValue
			}
			return os.Rename(replacement, documentPath)
		}, "office=third"},
		{"joined by another", func() error { writeSkillDocument(t, rootPath, "people", "fourth"); return nil }, "office=third,people=fourth"},
		{"removed", func() error { return os.RemoveAll(filepath.Dir(documentPath)) }, "people=fourth"},
	} {
		if errorValue := step.change(); errorValue != nil {
			t.Fatalf("%s: %v", step.name, errorValue)
		}
		if bodies := bodiesUnder(t, skillRegistry, rootPath); bodies != step.expected {
			t.Fatalf("%s: expected %s, got %s", step.name, step.expected, bodies)
		}
	}
	if remembered := len(skillRegistry.documentsByRoot[rootPath]); remembered != 1 {
		t.Fatalf("expected a skill that is gone to be forgotten, remembering %d", remembered)
	}
}

func TestWhatASkillSaysOfItsSourceIsTheDocumentThatWasRead(t *testing.T) {
	rootPath := t.TempDir()
	documentPath := writeSkillDocument(t, rootPath, "office", "Run <skill>/scripts/make.")
	content, errorValue := os.ReadFile(documentPath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	bundles, errorValue := NewSkillRegistry().DiscoverSkill(rootPath)
	if errorValue != nil || len(bundles) != 1 {
		t.Fatalf("expected one skill, got %v, %v", bundles, errorValue)
	}

	skillInstruction := bundles[0].SkillInstruction()
	if source := skillInstruction.Source; source.Path != documentPath || source.ByteSize != len(content) || source.SHA256 != hexadecimalSHA256(string(content)) {
		t.Fatalf("expected the record to name what was read, got %+v", source)
	}
	if skillInstruction.Prompt != "Run "+filepath.Dir(documentPath)+"/scripts/make." {
		t.Fatalf("got %q", skillInstruction.Prompt)
	}
}
