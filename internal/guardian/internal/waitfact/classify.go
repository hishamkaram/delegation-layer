package waitfact

import (
	"errors"
	"os/exec"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func Classify(cmd *exec.Cmd, waitErr error) (lifetimerecord.LifetimeWorkerWaitResult, *int) {
	if waitErr == nil {
		exitCode := 0
		return lifetimerecord.LifetimeWorkerWaitSuccess, &exitCode
	}
	processState := cmd.ProcessState
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		if exitErr != nil && exitErr.ProcessState != nil {
			processState = exitErr.ProcessState
		}
		if processState != nil {
			exitCode := processState.ExitCode()
			return lifetimerecord.LifetimeWorkerWaitExitError, &exitCode
		}
	}
	if processState != nil {
		exitCode := processState.ExitCode()
		return lifetimerecord.LifetimeWorkerWaitError, &exitCode
	}
	return lifetimerecord.LifetimeWorkerWaitError, nil
}
