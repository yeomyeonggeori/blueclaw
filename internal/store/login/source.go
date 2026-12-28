package login

import (
	"errors"
	"os"
	"regexp"
	"strings"
)

type Source func() (string, error)

var signedToken = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){2}$`)

func FromFile(path string) Source {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	return func() (string, error) {
		content, errorValue := os.ReadFile(path)
		return strings.TrimSpace(string(content)), errorValue
	}
}

func (source Source) present() (string, error) {
	token, errorValue := source()
	if errorValue != nil {
		return "", errorValue
	}
	if !signedToken.MatchString(token) {
		return "", errors.New("the database login is not a signed token")
	}
	return token, nil
}
