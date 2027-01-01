package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

const documentFileName = "SKILL.md"

type SkillLoader struct{}

func ParseDocument(document string) (SkillBundle, error) {
	trimmedDocument := strings.TrimSpace(document)
	if trimmedDocument == "" {
		return SkillBundle{}, os.ErrInvalid
	}
	metadata, instruction := parseSkillDocument(trimmedDocument)
	if strings.HasPrefix(trimmedDocument, "---\n") && strings.TrimSpace(metadata.Name) == "" {
		return SkillBundle{}, os.ErrInvalid
	}
	if strings.HasPrefix(trimmedDocument, "---\n") && strings.TrimSpace(instruction) == "" {
		return SkillBundle{}, os.ErrInvalid
	}
	if strings.TrimSpace(metadata.Description) == "" {
		metadata.Description = firstMarkdownParagraph(instruction)
	}
	return SkillBundle{Name: metadata.Name, Description: metadata.Description, ToolReferences: metadata.ToolReferences, RequiredEnvironmentVariables: metadata.RequiredEnvironmentVariables, RequiredAnyFilePaths: metadata.RequiredAnyFilePaths, DeliveryCheck: metadata.DeliveryCheck, Instruction: strings.TrimSpace(instruction)}, nil
}

func (skillLoader SkillLoader) LoadSkillBundle(directoryPath string) (SkillBundle, error) {
	document, errorValue := os.ReadFile(filepath.Join(directoryPath, documentFileName))
	if errorValue != nil {
		return SkillBundle{}, errorValue
	}
	return bundleFromDocument(directoryPath, string(document)), nil
}

func bundleFromDocument(directoryPath string, document string) SkillBundle {
	metadata, instruction := parseSkillDocument(document)
	if strings.TrimSpace(metadata.Name) == "" {
		metadata.Name = filepath.Base(directoryPath)
	}
	if strings.TrimSpace(metadata.Description) == "" {
		metadata.Description = firstMarkdownParagraph(instruction)
	}

	return SkillBundle{
		Name:                         metadata.Name,
		Description:                  metadata.Description,
		ToolReferences:               metadata.ToolReferences,
		RequiredEnvironmentVariables: metadata.RequiredEnvironmentVariables,
		RequiredAnyFilePaths:         metadata.RequiredAnyFilePaths,
		DeliveryCheck:                metadata.DeliveryCheck,
		Instruction:                  strings.TrimSpace(instruction),
		DirectoryPath:                directoryPath,
		ByteSize:                     len(document),
		SHA256:                       hexadecimalSHA256(document),
	}
}

func hexadecimalSHA256(document string) string {
	digest := sha256.Sum256([]byte(document))
	return hex.EncodeToString(digest[:])
}

type skillMetadata struct {
	Name                         string
	Description                  string
	ToolReferences               []ToolReference
	RequiredEnvironmentVariables []string
	RequiredAnyFilePaths         []string
	DeliveryCheck                string
}

func parseSkillDocument(document string) (skillMetadata, string) {
	trimmedDocument := strings.TrimSpace(document)
	if !strings.HasPrefix(trimmedDocument, "---\n") {
		return skillMetadata{}, document
	}
	remainingDocument := strings.TrimPrefix(trimmedDocument, "---\n")
	frontmatter, instruction, hasFrontmatter := strings.Cut(remainingDocument, "\n---")
	if !hasFrontmatter {
		return skillMetadata{}, document
	}
	return parseSkillFrontmatter(frontmatter), strings.TrimSpace(instruction)
}

func parseSkillFrontmatter(frontmatter string) skillMetadata {
	metadata := skillMetadata{}
	section := ""
	for _, line := range strings.Split(frontmatter, "\n") {
		trimmedLine := strings.TrimSpace(line)
		if trimmedLine == "" {
			continue
		}
		if strings.HasPrefix(trimmedLine, "- ") {
			metadata = appendSkillFrontmatterListItem(metadata, section, strings.TrimPrefix(trimmedLine, "- "))
			continue
		}
		key, value, hasKey := strings.Cut(trimmedLine, ":")
		if !hasKey {
			if section == "description" {
				metadata.Description = joinSkillDescription(metadata.Description, cleanSkillScalar(trimmedLine))
			}
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if value == "" {
			section = key
			continue
		}
		metadata = setSkillMetadataValue(metadata, key, value)
		section = key
	}
	metadata.ToolReferences = uniqueTrimmedSkillValues(metadata.ToolReferences)
	metadata.RequiredEnvironmentVariables = uniqueTrimmedSkillValues(metadata.RequiredEnvironmentVariables)
	metadata.RequiredAnyFilePaths = uniqueTrimmedSkillValues(metadata.RequiredAnyFilePaths)
	return metadata
}

// Agent Skills keeps client-specific data under metadata, and allowed-tools
// carries another harness's vocabulary rather than this one's, so a skill that
// has to conform to the specification says which tools it needs here.
const vendorToolReferencesKey = "kim.intern.tool-references"
const vendorRequiredEnvironmentKey = "kim.intern.requires-environment"

// A font, a template, a binary blob: something the machine either has or does
// not, that no operator is going to be told to set. The skill names every path
// that would do, and one of them being there is enough.
const vendorRequiredAnyFileKey = "kim.intern.requires-any-file"

const vendorDeliveryCheckKey = "kim.intern.delivery-check"

func setSkillMetadataValue(metadata skillMetadata, key string, value string) skillMetadata {
	switch key {
	case "name":
		metadata.Name = cleanSkillScalar(value)
	case "description":
		metadata.Description = joinSkillDescription(metadata.Description, cleanSkillScalar(value))
	case vendorToolReferencesKey:
		metadata.ToolReferences = append(metadata.ToolReferences, parseSkillToolReferences(value)...)
	case vendorRequiredEnvironmentKey:
		metadata.RequiredEnvironmentVariables = append(metadata.RequiredEnvironmentVariables, parseSkillSpaceSeparatedList(value)...)
	case vendorRequiredAnyFileKey:
		metadata.RequiredAnyFilePaths = append(metadata.RequiredAnyFilePaths, parseSkillSpaceSeparatedList(value)...)
	case vendorDeliveryCheckKey:
		metadata.DeliveryCheck = cleanSkillScalar(value)
	}
	return metadata
}

func appendSkillFrontmatterListItem(metadata skillMetadata, section string, value string) skillMetadata {
	cleanedValue := cleanSkillScalar(value)
	switch section {
	case vendorToolReferencesKey:
		metadata.ToolReferences = append(metadata.ToolReferences, ToolReference(cleanedValue))
	case vendorRequiredEnvironmentKey:
		metadata.RequiredEnvironmentVariables = append(metadata.RequiredEnvironmentVariables, cleanedValue)
	case vendorRequiredAnyFileKey:
		metadata.RequiredAnyFilePaths = append(metadata.RequiredAnyFilePaths, cleanedValue)
	}
	return metadata
}

func parseSkillToolReferences(value string) []ToolReference {
	toolNames := parseSkillSpaceSeparatedList(value)
	toolReferences := make([]ToolReference, 0, len(toolNames))
	for _, toolName := range toolNames {
		toolReferences = append(toolReferences, ToolReference(toolName))
	}
	return toolReferences
}

func parseSkillList(value string) []string {
	trimmedValue := strings.TrimSpace(value)
	if strings.HasPrefix(trimmedValue, "[") && strings.HasSuffix(trimmedValue, "]") {
		trimmedValue = strings.TrimSuffix(strings.TrimPrefix(trimmedValue, "["), "]")
	}
	values := []string{}
	for _, part := range strings.Split(trimmedValue, ",") {
		cleanedPart := cleanSkillScalar(part)
		if cleanedPart != "" {
			values = append(values, cleanedPart)
		}
	}
	return values
}

func parseSkillSpaceSeparatedList(value string) []string {
	if strings.Contains(value, ",") || strings.HasPrefix(strings.TrimSpace(value), "[") {
		return parseSkillList(value)
	}
	values := []string{}
	for _, part := range strings.Fields(value) {
		cleanedPart := cleanSkillScalar(part)
		if cleanedPart != "" {
			values = append(values, cleanedPart)
		}
	}
	return values
}

func cleanSkillScalar(value string) string {
	return strings.Trim(strings.TrimSpace(value), `"'`)
}

func uniqueTrimmedSkillValues[Value ~string](values []Value) []Value {
	trimmedValues := []Value{}
	seenValues := map[string]bool{}
	for _, value := range values {
		trimmedValue := strings.TrimSpace(string(value))
		if trimmedValue == "" || seenValues[trimmedValue] {
			continue
		}
		seenValues[trimmedValue] = true
		trimmedValues = append(trimmedValues, Value(trimmedValue))
	}
	return trimmedValues
}

func firstMarkdownParagraph(document string) string {
	lines := []string{}
	for _, line := range strings.Split(document, "\n") {
		trimmedLine := strings.TrimSpace(line)
		if trimmedLine == "" {
			if len(lines) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(trimmedLine, "#") {
			continue
		}
		lines = append(lines, trimmedLine)
	}
	return strings.Join(lines, " ")
}

func joinSkillDescription(left string, right string) string {
	if strings.TrimSpace(left) == "" {
		return strings.TrimSpace(right)
	}
	if strings.TrimSpace(right) == "" {
		return strings.TrimSpace(left)
	}
	return strings.TrimSpace(left) + " " + strings.TrimSpace(right)
}
