package processresult

import (
	"errors"
	"os"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

func WaitError(err error) error {
	if err == nil {
		return nil
	}
	// A joined infrastructure fault must not be hidden by an ExitError elsewhere
	// in the error tree. exec.Cmd.Wait's ordinary nonzero exit is a single chain.
	for current := err; current != nil; current = errors.Unwrap(current) {
		if _, multiple := current.(interface{ Unwrap() []error }); multiple {
			return err
		}
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) && exited.ProcessState != nil {
		return nil
	}
	return err
}

func Disposition(state *os.ProcessState, startErr error, diagnostic string) (string, int, string, error) {
	invocationState, exitCode := exitrecord.InvocationStarted, 0
	if startErr != nil {
		invocationState, exitCode, diagnostic = exitrecord.InvocationStartFailed, 1, startErr.Error()
	} else if state != nil {
		exitCode = state.ExitCode()
	} else {
		return "", 0, "", errors.New("successful Start has no observed process state")
	}
	return invocationState, exitCode, diagnostic, nil
}
