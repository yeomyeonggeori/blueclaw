package app

import (
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/config"
)

func TestAWorkspaceNamedTwiceIsReadForInstructionsOnce(t *testing.T) {
	workspaceRootPath := t.TempDir()
	t.Chdir(workspaceRootPath)
	runtimeConfiguration := config.RuntimeConfiguration{}
	runtimeConfiguration.Terminal.WorkspaceRootPath = workspaceRootPath

	namingTheWorkspace := 0
	for _, rootPath := range instructionRootPaths(runtimeConfiguration) {
		if directoryNamedBy(rootPath) == directoryNamedBy(workspaceRootPath) {
			namingTheWorkspace++
		}
	}

	if namingTheWorkspace != 1 {
		t.Fatalf("the workspace, named by its path and by the working directory, is read %d times for instructions; every instruction in it would reach the model that many times", namingTheWorkspace)
	}
}
