//go:build !js

package computer

import (
	"context"
	"os/exec"
)

type Command = exec.Cmd

func CommandContext(ctx context.Context, path string, arguments ...string) *Command {
	return exec.CommandContext(ctx, path, arguments...)
}
