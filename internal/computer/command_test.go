package computer

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const shell = "/bin/sh"

func runShell(t *testing.T, script string, prepare func(*Command)) (string, string, *Command, error) {
	t.Helper()
	ctx, cancelFunction := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelFunction()
	command := CommandContext(ctx, shell, "-c", script)
	var output, errorOutput bytes.Buffer
	command.Stdout = &output
	command.Stderr = &errorOutput
	if prepare != nil {
		prepare(command)
	}
	errorValue := command.Run()
	return output.String(), errorOutput.String(), command, errorValue
}

func TestACommandAnswersWithItsOutputAndExitCode(t *testing.T) {
	output, errorOutput, command, errorValue := runShell(t, "printf out; printf problem >&2; exit 3", nil)
	if output != "out" || errorOutput != "problem" {
		t.Fatalf("output %q and error output %q", output, errorOutput)
	}
	if errorValue == nil || errorValue.Error() != "exit status 3" {
		t.Fatalf("error %v", errorValue)
	}
	if command.ProcessState.ExitCode() != 3 {
		t.Fatalf("exit code %d", command.ProcessState.ExitCode())
	}
}

func TestACommandReadsItsInputEnvironmentAndDirectory(t *testing.T) {
	directory, errorValue := filepath.EvalSymlinks(t.TempDir())
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	output, _, _, errorValue := runShell(t, `cat; printf ' %s ' "$GREETING"; pwd -P`, func(command *Command) {
		command.Stdin = strings.NewReader("given")
		command.Env = []string{"GREETING=hello=there"}
		command.Dir = directory
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if output != "given hello=there "+directory+"\n" {
		t.Fatalf("output %q", output)
	}
}

func TestACommandThatDoesNotExistFailsToStart(t *testing.T) {
	command := CommandContext(context.Background(), "/no/such/program")
	if errorValue := command.Run(); errorValue == nil || command.Process != nil {
		t.Fatalf("error %v, process %v", errorValue, command.Process)
	}
}

func TestACommandIsTalkedToWhileItRuns(t *testing.T) {
	ctx, cancelFunction := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelFunction()
	command := CommandContext(ctx, shell, "-c", `while read -r line; do echo "heard $line"; done`)
	input, _ := command.StdinPipe()
	output, _ := command.StdoutPipe()
	if errorValue := command.Start(); errorValue != nil {
		t.Fatal(errorValue)
	}
	heard := bufio.NewReader(output)
	for _, word := range []string{"one", "two"} {
		_, _ = io.WriteString(input, word+"\n")
		if line, _ := heard.ReadString('\n'); line != "heard "+word+"\n" {
			t.Fatalf("line %q", line)
		}
	}
	_ = input.Close()
	_, _ = io.Copy(io.Discard, heard)
	if errorValue := command.Wait(); errorValue != nil {
		t.Fatal(errorValue)
	}
}

func TestCancellingEndsWhatTheCommandStarted(t *testing.T) {
	ctx, cancelFunction := context.WithCancel(context.Background())
	defer cancelFunction()
	command := CommandContext(ctx, shell, "-c", "sleep 60 & echo $!; wait")
	KillGroupOnCancel(command)
	output, _ := command.StdoutPipe()
	if errorValue := command.Start(); errorValue != nil {
		t.Fatal(errorValue)
	}
	childID, _ := bufio.NewReader(output).ReadString('\n')
	cancelFunction()
	if errorValue := command.Wait(); errorValue == nil {
		t.Fatal("a cancelled command reported success")
	}
	expectEnds(t, strings.TrimSpace(childID))
}

func TestACommandCutShortSaysWhatEndedIt(t *testing.T) {
	ctx, cancelFunction := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelFunction()
	command := CommandContext(ctx, shell, "-c", "sleep 60")
	KillGroupOnCancel(command)
	if errorValue := command.Run(); errorValue == nil {
		t.Fatal("a command cut short reported success")
	}
	if signalName := KillingSignalName(command); signalName != "killed" {
		t.Fatalf("signal %q", signalName)
	}
	if exitCode := command.ProcessState.ExitCode(); exitCode != -1 {
		t.Fatalf("exit code %d", exitCode)
	}
}

func expectEnds(t *testing.T, processID string) {
	t.Helper()
	for attempt := 0; isRunning(t, processID); attempt++ {
		if attempt == 50 {
			t.Fatalf("process %s still runs", processID)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func isRunning(t *testing.T, processID string) bool {
	t.Helper()
	_, _, _, errorValue := runShell(t, "kill -0 "+processID, nil)
	return errorValue == nil
}

func TestMarkedProcessesAreKilledWhereverTheyWent(t *testing.T) {
	if _, errorValue := os.Stat("/proc/self/environ"); errorValue != nil {
		t.Skip("this system has no /proc")
	}
	command := CommandContext(context.Background(), shell, "-c", "sleep 60 & echo $!; wait")
	command.Env = []string{"PATH=/usr/bin:/bin", "COMPUTER_TEST_MARK=1"}
	output, _ := command.StdoutPipe()
	if errorValue := command.Start(); errorValue != nil {
		t.Fatal(errorValue)
	}
	childID, _ := bufio.NewReader(output).ReadString('\n')
	if killedCount := KillMarkedProcesses("COMPUTER_TEST_MARK=1"); killedCount == 0 {
		t.Fatal("no marked process was killed")
	}
	_ = command.Wait()
	expectEnds(t, strings.TrimSpace(childID))
}

func TestAnExecutableIsFoundOnTheSearchPathOrReportedMissing(t *testing.T) {
	searchPaths := []string{"/no/such/directory", "/usr/bin", "/bin"}
	foundPath, errorValue := FindExecutable("cat", searchPaths)
	if errorValue != nil || !filepath.IsAbs(foundPath) {
		t.Fatalf("path %q, error %v", foundPath, errorValue)
	}
	if _, errorValue := FindExecutable("no-such-program-here", searchPaths); !errors.Is(errorValue, ErrExecutableNotFound) {
		t.Fatalf("error %v", errorValue)
	}
}
