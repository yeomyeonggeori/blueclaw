//go:build js

package computer

import (
	"context"
	"io"
	"strconv"
	"strings"
	"time"
)

const (
	outputGraceAfterKill = 2 * time.Second
	signallingTimeout    = 10 * time.Second
)

const killMarkedProcessesScript = `
killed=0
for record in /proc/[0-9]*/environ; do
	process=${record#/proc/}
	process=${process%/environ}
	if tr '\0' '\n' 2>/dev/null <"$record" | grep -qxF -- "$1"; then
		kill -s KILL -- "-$process" 2>/dev/null || kill -s KILL "$process" 2>/dev/null && killed=$((killed + 1))
	fi
done
echo "$killed"
`

func KillGroupOnCancel(command *Command) {
	StartInOwnGroup(command)
	command.WaitDelay = outputGraceAfterKill
}

func StartInOwnGroup(command *Command) {
	command.killsGroup = true
}

func StartOnTerminal(command *Command) (io.ReadWriteCloser, error) {
	command.isTerminal = true
	input, errorValue := command.StdinPipe()
	if errorValue != nil {
		return nil, errorValue
	}
	output, errorValue := command.StdoutPipe()
	if errorValue != nil {
		return nil, errorValue
	}
	return terminal{Writer: input, Reader: output, input: input, output: output}, command.Start()
}

type terminal struct {
	io.Reader
	io.Writer
	input  io.Closer
	output io.Closer
}

func (opened terminal) Close() error {
	_ = opened.input.Close()
	return opened.output.Close()
}

func GroupOf(command *Command) (int, bool) {
	if command.Process == nil {
		return 0, false
	}
	return command.Process.Pid, true
}

func KillGroup(groupID int) error {
	_, errorValue := runScript(`kill -s KILL -- "-$1"`, strconv.Itoa(groupID))
	return errorValue
}

func KillingSignalName(command *Command) string {
	if command.ProcessState == nil || !command.ProcessState.isKilled {
		return ""
	}
	return linuxKillSignalName
}

func KillMarkedProcesses(environmentMarker string) int {
	output, _ := runScript(killMarkedProcessesScript, environmentMarker)
	killedCount, _ := strconv.Atoi(strings.TrimSpace(output))
	return killedCount
}

func runScript(script string, argument string) (string, error) {
	ctx, cancelFunction := context.WithTimeout(context.Background(), signallingTimeout)
	defer cancelFunction()
	output, errorValue := CommandContext(ctx, "/bin/sh", "-c", script, "sh", argument).CombinedOutput()
	return string(output), errorValue
}
