package computer

import "errors"

var ErrExecutableNotFound = errors.New("executable was not found in the runtime PATH")
