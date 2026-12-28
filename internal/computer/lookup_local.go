//go:build !js

package computer

import (
	"errors"
	"os"
	"path/filepath"
)

func FindExecutable(name string, searchPaths []string) (string, error) {
	if filepath.IsAbs(name) {
		return filepath.EvalSymlinks(name)
	}
	for _, searchPath := range searchPaths {
		candidatePath := filepath.Join(searchPath, name)
		information, errorValue := os.Stat(candidatePath)
		if errorValue == nil && !information.IsDir() {
			return filepath.EvalSymlinks(candidatePath)
		}
	}
	return "", ErrExecutableNotFound
}

func CheckDirectory(path string) error {
	information, errorValue := os.Stat(path)
	if errorValue != nil {
		return errorValue
	}
	if !information.IsDir() {
		return errors.New("working directory is not a directory")
	}
	return nil
}
