//go:build js

package computer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/workerhost"
)

type Command struct {
	Path         string
	Args         []string
	Env          []string
	Dir          string
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
	WaitDelay    time.Duration
	Process      *Process
	ProcessState *ProcessState

	ctx         context.Context
	killsGroup  bool
	isTerminal  bool
	copying     sync.WaitGroup
	stopKilling func() bool
}

const (
	exitCodeOfKilled    = -1
	linuxKillSignal     = 9
	linuxKillSignalName = "killed"
)

type Process struct {
	Pid      int
	running  workerhost.Process
	isKilled atomic.Bool
}

func (process *Process) Kill() error {
	process.isKilled.Store(true)
	process.running.Kill(linuxKillSignal)
	return nil
}

type ProcessState struct {
	exitCode int
	isKilled bool
}

func (process *Process) stateAfter(exitCode int) *ProcessState {
	if exitCode != 0 && process.isKilled.Load() {
		return &ProcessState{exitCode: exitCodeOfKilled, isKilled: true}
	}
	return &ProcessState{exitCode: exitCode}
}

func (state *ProcessState) ExitCode() int {
	return state.exitCode
}

type ExitError struct {
	Code int
}

func (exitError *ExitError) Error() string {
	return "exit status " + strconv.Itoa(exitError.Code)
}

func CommandContext(ctx context.Context, path string, arguments ...string) *Command {
	return &Command{ctx: ctx, Path: path, Args: append([]string{path}, arguments...)}
}

func (command *Command) StdinPipe() (io.WriteCloser, error) {
	reader, writer := io.Pipe()
	command.Stdin = reader
	return writer, nil
}

func (command *Command) StdoutPipe() (io.ReadCloser, error) {
	reader, writer := io.Pipe()
	command.Stdout = writer
	return reader, nil
}

func (command *Command) StderrPipe() (io.ReadCloser, error) {
	reader, writer := io.Pipe()
	command.Stderr = writer
	return reader, nil
}

func (command *Command) Start() error {
	running, errorValue := workerhost.StartProcess(command.ctx, workerhost.Program{
		Path:        command.Path,
		Arguments:   command.Args[1:],
		Directory:   command.Dir,
		Environment: command.Env,
		HasInput:    command.Stdin != nil,
		IsTerminal:  command.isTerminal,
	})
	if errorValue != nil {
		return errorValue
	}
	command.Process = &Process{Pid: running.ID(), running: running}
	command.stopKilling = context.AfterFunc(command.ctx, command.kill)
	if command.Stdin != nil {
		go feed(running.Input(), command.Stdin)
	}
	command.collect(command.Stdout, running.Output())
	command.collect(command.Stderr, running.ErrorOutput())
	return nil
}

func feed(input io.WriteCloser, source io.Reader) {
	_, _ = io.Copy(input, source)
	_ = input.Close()
}

func (command *Command) collect(destination io.Writer, output io.Reader) {
	command.copying.Go(func() {
		if destination == nil {
			destination = io.Discard
		}
		_, _ = io.Copy(destination, output)
		if pipe, isPipe := destination.(*io.PipeWriter); isPipe {
			_ = pipe.Close()
		}
	})
}

func (command *Command) kill() {
	_ = command.Process.Kill()
	if command.killsGroup {
		_ = KillGroup(command.Process.Pid)
	}
}

func (command *Command) Wait() error {
	exitCode, errorValue := command.Process.running.ExitCode()
	if errorValue != nil {
		return errorValue
	}
	command.awaitOutput()
	command.stopKilling()
	command.ProcessState = command.Process.stateAfter(exitCode)
	if command.ctx.Err() != nil {
		return command.ctx.Err()
	}
	if exitCode != 0 {
		return &ExitError{Code: exitCode}
	}
	return nil
}

func (command *Command) awaitOutput() {
	copied := make(chan struct{})
	go func() {
		command.copying.Wait()
		close(copied)
	}()
	select {
	case <-copied:
		return
	case <-command.ctx.Done():
	}
	select {
	case <-copied:
	case <-time.After(command.WaitDelay):
	}
}

func (command *Command) Run() error {
	if errorValue := command.Start(); errorValue != nil {
		return errorValue
	}
	return command.Wait()
}

func (command *Command) CombinedOutput() ([]byte, error) {
	if command.Stdout != nil || command.Stderr != nil {
		return nil, errors.New("the output of this command already goes elsewhere")
	}
	output := &sharedBuffer{}
	command.Stdout = output
	command.Stderr = output
	errorValue := command.Run()
	return output.Bytes(), errorValue
}

type sharedBuffer struct {
	mutex   sync.Mutex
	content bytes.Buffer
}

func (buffer *sharedBuffer) Write(content []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.content.Write(content)
}

func (buffer *sharedBuffer) Bytes() []byte {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return bytes.Clone(buffer.content.Bytes())
}
