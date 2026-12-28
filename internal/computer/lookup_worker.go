//go:build js

package computer

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"
)

const lookupTimeout = 2 * time.Minute

const findExecutableScript = `found=$(command -v -- "$1") && readlink -f -- "$found"`

func FindExecutable(name string, searchPaths []string) (string, error) {
	if path.IsAbs(name) {
		return name, nil
	}
	ctx, cancelFunction := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancelFunction()
	command := CommandContext(ctx, "/bin/sh", "-c", findExecutableScript, "sh", name)
	command.Env = []string{"PATH=" + strings.Join(searchPaths, ":")}
	output, errorValue := command.CombinedOutput()
	if exitError := (*ExitError)(nil); errors.As(errorValue, &exitError) {
		return "", ErrExecutableNotFound
	}
	if errorValue != nil {
		return "", errorValue
	}
	return strings.TrimSpace(string(output)), nil
}

func CheckDirectory(string) error {
	return nil
}
