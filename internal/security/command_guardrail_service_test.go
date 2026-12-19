package security

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/config"
)

func TestCommandPlanUsesPOSIXHelperForExecutionIdentity(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root cannot build terminal command plans")
	}

	currentUser, errorValue := user.Current()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	currentGroup, errorValue := user.LookupGroupId(currentUser.Gid)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	workspaceRootPath := t.TempDir()
	commandGuardrailService := NewCommandGuardrailService(config.TerminalConfiguration{
		Mode:                  "native",
		WorkspaceRootPath:     workspaceRootPath,
		AllowNetwork:          true,
		AllowInteractiveShell: true,
		POSIXHelperPath:       "/usr/local/bin/blueclaw-posix-helper",
		TimeoutSecond:         3,
	})

	commandPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{
		Command: "printf ready",
		ExecutionIdentity: ExecutionIdentity{
			UserName:          currentUser.Username,
			GroupName:         currentGroup.Name,
			HomeDirectoryPath: workspaceRootPath,
		},
	})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if commandPlan.ExecutablePath != "/usr/local/bin/blueclaw-posix-helper" {
		t.Fatalf("expected POSIX helper executable, got %+v", commandPlan)
	}
	if len(commandPlan.Arguments) < 12 || commandPlan.Arguments[0] != "exec" {
		t.Fatalf("expected POSIX helper arguments, got %+v", commandPlan.Arguments)
	}
	if !strings.Contains(strings.Join(commandPlan.Arguments, " "), "--cwd "+workspaceRootPath) {
		t.Fatalf("expected helper cwd argument, got %+v", commandPlan.Arguments)
	}
	if commandPlan.WorkingDirectoryPath != workspaceRootPath {
		t.Fatalf("expected helper process to start from workspace root, got %+v", commandPlan)
	}
	if commandPlan.EnvironmentVariables["HOME"] != workspaceRootPath {
		t.Fatalf("expected POSIX HOME environment, got %+v", commandPlan.EnvironmentVariables)
	}
	if commandPlan.EnvironmentVariables["PATH"] != RuntimePATH() {
		t.Fatalf("expected the agent's own PATH, got %+v", commandPlan.EnvironmentVariables)
	}
	if _, isPresent := commandPlan.EnvironmentVariables["BLUECLAW_TASK_TMP"]; isPresent {
		t.Fatalf("expected no task tmp environment outside a task run, got %+v", commandPlan.EnvironmentVariables)
	}
	if commandPlan.EnvironmentVariables["BLUECLAW_REQUESTER_ARTIFACTS"] != workspaceRootPath+"/artifacts" {
		t.Fatalf("expected requester artifacts environment, got %+v", commandPlan.EnvironmentVariables)
	}
	if commandPlan.EnvironmentVariables["TMPDIR"] != workspaceRootPath+"/tmp/.runtime/tmp" {
		t.Fatalf("expected requester runtime tmp environment, got %+v", commandPlan.EnvironmentVariables)
	}
	if commandPlan.EnvironmentVariables["BUN_TMPDIR"] != workspaceRootPath+"/tmp/.runtime/bun/tmp" {
		t.Fatalf("expected requester Bun tmp environment, got %+v", commandPlan.EnvironmentVariables)
	}
	if commandPlan.EnvironmentVariables["BUN_INSTALL"] != workspaceRootPath+"/tmp/.runtime/bun/install" {
		t.Fatalf("expected requester Bun install environment, got %+v", commandPlan.EnvironmentVariables)
	}
	if commandPlan.Timeout != 3*time.Second {
		t.Fatalf("expected timeout to survive POSIX wrapping, got %+v", commandPlan.Timeout)
	}
}

const supervisorPATH = "/opt/example/python/bin:/usr/bin:/bin"

func TestSanitizeEnvironmentIgnoresRequesterPATH(t *testing.T) {
	t.Setenv("PATH", supervisorPATH)
	environmentVariables := sanitizeEnvironmentVariables(map[string]string{
		"PATH":               "/workspace/private/people/person-1/bin",
		"HOME":               "/workspace/private/people/person-1",
		"XDG_CACHE_HOME":     "/workspace/private/people/person-1/tmp/.runtime/cache",
		"OPENROUTER_API_KEY": "secret",
	}, "/workspace")

	if environmentVariables["PATH"] != supervisorPATH {
		t.Fatalf("expected requester PATH to give way to the one the agent was started with, got %+v", environmentVariables)
	}
	if environmentVariables["XDG_CACHE_HOME"] != "/workspace/private/people/person-1/tmp/.runtime/cache" {
		t.Fatalf("expected the workspace managed cache home to survive sanitization, got %+v", environmentVariables)
	}
	if _, isPresent := environmentVariables["OPENROUTER_API_KEY"]; isPresent {
		t.Fatalf("expected an unmanaged variable to be dropped, got %+v", environmentVariables)
	}
}

func TestApplyPOSIXEnvironmentGivesTheAgentsOwnPATH(t *testing.T) {
	t.Setenv("PATH", supervisorPATH)
	environmentVariables := applyPOSIXEnvironment(map[string]string{
		"PATH": "/workspace/private/people/person-1/bin",
	}, ExecutionIdentity{
		HomeDirectoryPath: "/workspace/private/people/person-1",
	})

	if environmentVariables["PATH"] != supervisorPATH {
		t.Fatalf("expected the agent's own PATH after POSIX environment, got %+v", environmentVariables)
	}
}

func TestCommandPlanKeepsPrivateCWDInsideHelperArguments(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root cannot build terminal command plans")
	}

	currentUser, errorValue := user.Current()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	currentGroup, errorValue := user.LookupGroupId(currentUser.Gid)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	workspaceRootPath := t.TempDir()
	privateWorkingDirectoryPath := workspaceRootPath + "/private/people/person-1/tmp/task/deck"
	commandGuardrailService := NewCommandGuardrailService(config.TerminalConfiguration{
		Mode:                  "native",
		WorkspaceRootPath:     workspaceRootPath,
		AllowNetwork:          true,
		AllowInteractiveShell: true,
		POSIXHelperPath:       "/usr/local/bin/blueclaw-posix-helper",
		TimeoutSecond:         3,
	})

	commandPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{
		Command:              "pwd",
		WorkingDirectoryPath: privateWorkingDirectoryPath,
		ExecutionIdentity: ExecutionIdentity{
			UserName:          currentUser.Username,
			GroupName:         currentGroup.Name,
			HomeDirectoryPath: workspaceRootPath,
		},
	})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if commandPlan.WorkingDirectoryPath != workspaceRootPath {
		t.Fatalf("expected helper process cwd to avoid requester-private path, got %+v", commandPlan)
	}
	if !strings.Contains(strings.Join(commandPlan.Arguments, " "), "--cwd "+privateWorkingDirectoryPath) {
		t.Fatalf("expected requester cwd only in helper arguments, got %+v", commandPlan.Arguments)
	}
}

func TestCommandPlanDefersPathAccessToPOSIXPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root cannot build terminal command plans")
	}

	workspaceRootPath := t.TempDir()
	commandGuardrailService := NewCommandGuardrailService(config.TerminalConfiguration{
		Mode:                  "native",
		WorkspaceRootPath:     workspaceRootPath,
		AllowNetwork:          true,
		AllowInteractiveShell: true,
		TimeoutSecond:         3,
	})

	commandPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{
		Command:              "cat /etc/passwd",
		WorkingDirectoryPath: workspaceRootPath,
	})

	if errorValue != nil {
		t.Fatalf("expected operating system permissions to remain the path boundary: %v", errorValue)
	}
	if commandPlan.Stdin != "cat /etc/passwd" {
		t.Fatalf("expected command to pass through unchanged, got %q", commandPlan.Stdin)
	}
}

func TestCommandGuardrailAllowsWorkspaceCapabilityCLIExecutable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root cannot build terminal command plans")
	}

	workspaceRootPath := t.TempDir()
	capabilityPath := workspaceRootPath + "/tools/capability"
	if errorValue := os.MkdirAll(workspaceRootPath+"/tools", 0700); errorValue != nil {
		t.Fatal(errorValue)
	}
	if errorValue := os.WriteFile(capabilityPath, []byte("#!/bin/sh\n"), 0700); errorValue != nil {
		t.Fatal(errorValue)
	}
	commandGuardrailService := NewCommandGuardrailService(config.TerminalConfiguration{
		Mode:                  "native",
		WorkspaceRootPath:     workspaceRootPath,
		AllowNetwork:          true,
		AllowInteractiveShell: true,
		TimeoutSecond:         3,
	})

	commandPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{
		ExecutableName:       capabilityPath,
		Arguments:            []string{"list"},
		WorkingDirectoryPath: workspaceRootPath,
	})

	if errorValue != nil {
		t.Fatalf("expected workspace capability CLI to be allowed, got %v", errorValue)
	}
	expectedCapabilityPath, errorValue := filepath.EvalSymlinks(capabilityPath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if commandPlan.ExecutablePath != expectedCapabilityPath {
		t.Fatalf("expected capability executable path, got %+v", commandPlan)
	}
}

func TestAnAgentTurnIsNotCutToTheLengthOfOneShellCommand(t *testing.T) {
	commandGuardrailService := NewCommandGuardrailService(config.TerminalConfiguration{
		Mode:              "native",
		WorkspaceRootPath: t.TempDir(),
		AllowNetwork:      true,
		TimeoutSecond:     120,
	})

	agentPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{ExecutableName: "sh", IsHarnessAgent: true})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	commandPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{ExecutableName: "sh", TimeoutSecond: 3600})
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if agentPlan.Timeout != HarnessAgentTimeoutSecond*time.Second {
		t.Fatalf("a harness agent runs a whole turn, many commands long, and was cut at %s", agentPlan.Timeout)
	}
	if commandPlan.Timeout != 120*time.Second {
		t.Fatalf("a command the model asks for still stops at the terminal's limit, got %s", commandPlan.Timeout)
	}
}

func TestAnExecutableIsHandedTheInputItWasGiven(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root cannot build terminal command plans")
	}
	commandGuardrailService := NewCommandGuardrailService(config.TerminalConfiguration{
		Mode:              "native",
		WorkspaceRootPath: t.TempDir(),
		AllowNetwork:      true,
		TimeoutSecond:     3,
	})
	executablePath, errorValue := os.Executable()
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	commandPlan, errorValue := commandGuardrailService.BuildCommandPlan(CommandRequest{
		ExecutableName: executablePath,
		Arguments:      []string{"memory-read"},
		Stdin:          `{"storePaths":["/workspace/private/people/person-1/.memory"]}`,
	})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if commandPlan.Stdin != `{"storePaths":["/workspace/private/people/person-1/.memory"]}` {
		t.Fatalf("an executable that reads its request from standard input starts with nothing on it, which made every memory recall fail with EOF; got %q", commandPlan.Stdin)
	}
}
