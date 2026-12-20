package gitresult

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const FatalExit = 128

type gitExitCoder interface {
	ExitCode() int
}

// ExitedOnlyWith reports whether err records exactly one native Git exit
// with code and no independent fault. The execution runner joins stream,
// close, scope, and context errors with the wait result; any such cause, or a
// signal exit reported as -1, is not a clean exit.
func ExitedOnlyWith(err error, code int) bool {
	exits := 0
	onlyExits := prooferr.AllErrorCauses(err, func(cause error) bool {
		var exitCoder gitExitCoder
		if !errors.As(cause, &exitCoder) || exitCoder.ExitCode() != code {
			return false
		}
		exits++
		return true
	})
	return onlyExits && exits == 1
}

func WithStderr(err error, stderr []byte) error {
	if err == nil {
		return nil
	}
	if len(stderr) == 0 {
		return err
	}
	return fmt.Errorf("%w: %s", err, TrimNewline(string(stderr)))
}

func TrimNewline(value string) string {
	if strings.HasSuffix(value, "\n") {
		return value[:len(value)-1]
	}
	return value
}
