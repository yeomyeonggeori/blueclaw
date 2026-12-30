package artifactpath

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

func InBody(body string) []string {
	var document any
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &document) != nil {
		return inText(body)
	}
	paths := inValue(document)
	return append(paths, inText(body)...)
}

func Named(body string) []string {
	var document any
	if json.Unmarshal([]byte(strings.TrimSpace(body)), &document) != nil {
		return inText(body)
	}
	return namedIn(document)
}

func namedIn(value any) []string {
	paths := []string{}
	switch typedValue := value.(type) {
	case map[string]any:
		for key, field := range typedValue {
			if path, isString := field.(string); isString && isPathKey(key) && isArtifactPath(path) {
				paths = append(paths, path)
				continue
			}
			paths = append(paths, namedIn(field)...)
		}
	case []any:
		for _, item := range typedValue {
			paths = append(paths, namedIn(item)...)
		}
	case string:
		return inText(typedValue)
	}
	return paths
}

func inValue(value any) []string {
	switch typedValue := value.(type) {
	case map[string]any:
		return inMap(typedValue)
	case []any:
		paths := []string{}
		for _, item := range typedValue {
			paths = append(paths, inValue(item)...)
		}
		return paths
	case string:
		if isArtifactPath(typedValue) {
			return []string{typedValue}
		}
		return inText(typedValue)
	default:
		return nil
	}
}

func inMap(document map[string]any) []string {
	paths := []string{}
	for key, value := range document {
		if isPathKey(key) {
			if path, isString := value.(string); isString && isArtifactPath(path) {
				paths = append(paths, path)
				continue
			}
		}
		paths = append(paths, inValue(value)...)
	}
	return paths
}

func isPathKey(key string) bool {
	switch strings.TrimSpace(key) {
	case "path", "devicePath", "relativePath":
		return true
	default:
		return false
	}
}

func inText(text string) []string {
	replacer := strings.NewReplacer("\"", " ", "'", " ", "`", " ", ",", " ", "}", " ", "]", " ", "\n", " ", "\t", " ")
	paths := []string{}
	for _, token := range strings.Fields(replacer.Replace(text)) {
		trimmedToken := strings.TrimSpace(token)
		if isArtifactPath(trimmedToken) {
			paths = append(paths, trimmedToken)
		}
	}
	return paths
}

func isArtifactPath(path string) bool {
	normalizedPath := strings.TrimSpace(filepath.ToSlash(path))
	if normalizedPath == "" {
		return false
	}
	return strings.HasPrefix(normalizedPath, "artifacts/") ||
		strings.Contains(normalizedPath, "/artifacts/")
}
