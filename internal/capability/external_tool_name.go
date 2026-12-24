package capability

import "strings"

const externalToolNameSeparator = "__"

func ExternalToolNamePrefix(serverName string) string {
	return serverName + externalToolNameSeparator
}

func IsExternalToolName(toolName string) bool {
	serverName, publishedName, isSeparated := strings.Cut(strings.TrimSpace(toolName), externalToolNameSeparator)
	return isSeparated && serverName != "" && publishedName != ""
}
