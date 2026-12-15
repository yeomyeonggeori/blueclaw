//go:build !nobundledharness

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const virtualCRMImportToolName = "crm_record_import"

type virtualCRMImportFile struct {
	path     string
	filename string
	records  int
}

func virtualCRMImportFileOf(workspacePath string, requestBody []byte) (virtualCRMImportFile, string) {
	attachments, _ := virtualCapabilityInput(requestBody)["attachments"].([]any)
	if len(attachments) != 1 {
		return virtualCRMImportFile{}, "an import names one file in attachments"
	}
	path, _ := attachments[0].(string)
	content, errorValue := os.ReadFile(filepath.Join(workspacePath, strings.TrimPrefix(path, "/workspace/")))
	if errorValue != nil {
		return virtualCRMImportFile{}, path + " could not be read as the person who asked"
	}
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	return virtualCRMImportFile{path: path, filename: filepath.Base(path), records: len(lines) - 1}, ""
}

func (service *virtualCapabilityService) crmImportTargetResponse(requestBody []byte) string {
	file, unreadable := virtualCRMImportFileOf(service.workspacePath, requestBody)
	if unreadable != "" {
		return virtualCapabilityInvalidInput(virtualCRMImportToolName, unreadable)
	}
	return virtualCapabilityTargetResolved(virtualCRMImportToolName, map[string]any{
		"inputField": "attachments",
		"ids":        []string{file.path},
		"title":      file.filename,
		"preview":    fmt.Sprintf("creates %d, updates 0, skips 0", file.records),
	})
}

func (service *virtualCapabilityService) crmImportResponse(requestBody []byte) string {
	file, unreadable := virtualCRMImportFileOf(service.workspacePath, requestBody)
	if unreadable != "" {
		return virtualCapabilityInvalidInput(virtualCRMImportToolName, unreadable)
	}
	return virtualCapabilitySuccess(virtualCRMImportToolName, map[string]any{
		"dryRun":  false,
		"written": true,
		"created": file.records,
		"updated": 0,
		"skipped": 0,
		"refused": 0,
		"rows":    []any{},
	})
}
