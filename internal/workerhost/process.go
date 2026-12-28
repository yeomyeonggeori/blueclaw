//go:build js

package workerhost

import (
	"context"
	"io"
	"strings"
	"syscall/js"
)

type Program struct {
	Path        string
	Arguments   []string
	Directory   string
	Environment []string
	HasInput    bool
	IsTerminal  bool
}

type Process struct {
	handle js.Value
}

func StartProcess(ctx context.Context, program Program) (Process, error) {
	installed, errorValue := host()
	if errorValue != nil {
		return Process{}, errorValue
	}
	handle, errorValue := await(ctx, installed.Call("start", program.commandLine(), program.options()))
	return Process{handle: handle}, errorValue
}

func (program Program) commandLine() js.Value {
	commandLine := []any{program.Path}
	for _, argument := range program.Arguments {
		commandLine = append(commandLine, argument)
	}
	return js.ValueOf(commandLine)
}

func (program Program) options() js.Value {
	options := map[string]any{"env": program.environment()}
	if program.Directory != "" {
		options["cwd"] = program.Directory
	}
	if program.HasInput {
		options["stdin"] = "pipe"
	}
	if program.IsTerminal {
		options["pty"] = true
	}
	return js.ValueOf(options)
}

func (program Program) environment() map[string]any {
	environment := map[string]any{}
	for _, entry := range program.Environment {
		name, value, _ := strings.Cut(entry, "=")
		environment[name] = value
	}
	return environment
}

func (process Process) ID() int {
	return process.handle.Get("pid").Int()
}

func (process Process) Input() io.WriteCloser {
	return newStreamWriter(process.handle.Get("stdin"))
}

func (process Process) Output() io.Reader {
	return readerOrNothing(process.handle.Get("stdout"))
}

func (process Process) ErrorOutput() io.Reader {
	return readerOrNothing(process.handle.Get("stderr"))
}

func readerOrNothing(stream js.Value) io.Reader {
	if stream.IsNull() || stream.IsUndefined() {
		return strings.NewReader("")
	}
	return newStreamReader(stream)
}

func (process Process) ExitCode() (int, error) {
	exitCode, errorValue := await(context.Background(), process.handle.Get("exitCode"))
	if errorValue != nil {
		return -1, errorValue
	}
	return exitCode.Int(), nil
}

func (process Process) Kill(signal int) {
	process.handle.Call("kill", signal)
}
