//go:build !js

package computer

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const outputGraceAfterKill = 2 * time.Second

func KillGroupOnCancel(command *Command) {
	StartInOwnGroup(command)
	command.Cancel = func() error {
		if command.Process == nil {
			return os.ErrProcessDone
		}
		return KillGroup(command.Process.Pid)
	}
	command.WaitDelay = outputGraceAfterKill
}

func StartInOwnGroup(command *Command) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func StartOnTerminal(command *Command) (io.ReadWriteCloser, error) {
	return pty.Start(command)
}

func GroupOf(command *Command) (int, bool) {
	if command.Process == nil {
		return 0, false
	}
	groupID, errorValue := syscall.Getpgid(command.Process.Pid)
	if errorValue != nil || groupID == syscall.Getpgrp() {
		return 0, false
	}
	return groupID, true
}

func KillGroup(groupID int) error {
	return syscall.Kill(-groupID, syscall.SIGKILL)
}

// The kernel taking a process away and the process deciding to fail are different
// answers, and an exit code alone cannot tell them apart: a shell reports both as a
// number, and a command that traps its signal exits 0 after being cut short.
func KillingSignalName(command *Command) string {
	if command.ProcessState == nil {
		return ""
	}
	waitStatus, isWaitStatus := command.ProcessState.Sys().(syscall.WaitStatus)
	if !isWaitStatus || !waitStatus.Signaled() {
		return ""
	}
	return waitStatus.Signal().String()
}

func KillMarkedProcesses(environmentMarker string) int {
	killedCount := 0
	for _, processID := range processIDsWithEnvironmentMarker("/proc", environmentMarker) {
		if KillGroup(processID) == nil || syscall.Kill(processID, syscall.SIGKILL) == nil {
			killedCount++
		}
	}
	return killedCount
}

func processIDsWithEnvironmentMarker(procRootPath string, environmentMarker string) []int {
	entries, errorValue := os.ReadDir(procRootPath)
	if errorValue != nil {
		return nil
	}
	markerRecord := append([]byte(environmentMarker), 0)
	ownProcessID := os.Getpid()
	var processIDs []int
	for _, entry := range entries {
		processID, errorValue := strconv.Atoi(entry.Name())
		if errorValue != nil || processID == ownProcessID {
			continue
		}
		environ, errorValue := os.ReadFile(filepath.Join(procRootPath, entry.Name(), "environ"))
		if errorValue != nil {
			continue
		}
		if bytes.Contains(environ, markerRecord) {
			processIDs = append(processIDs, processID)
		}
	}
	return processIDs
}
