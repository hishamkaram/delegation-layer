package shutdown

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/interrupt"
	"golang.org/x/sys/unix"
)

// Run owns the immutable shutdown snapshot; the model only renders signal
// effects. Native terminal hangup does not imply a Go notification was delivered.
type Evidence struct {
	Signal           os.Signal
	InputHangup      bool
	ObservationError error
}

func (evidence Evidence) ExitDecision(code int, runErr error, input *os.File) (int, error) {
	// Explicit f+Enter retains the user's force choice. Signal grace expiry
	// uses its signal code instead; independent faults below still win.
	if code != 3 {
		if evidence.Signal != nil {
			code = interrupt.ExitCode(evidence.Signal)
		} else if evidence.InputHangup {
			code = 129
		}
	}
	if evidence.ObservationError == nil && (evidence.Signal == syscall.SIGHUP || evidence.InputHangup) && InputHangupError(runErr, input) {
		// HUP or verified terminal loss accounts for the expected read failure
		// without depending on a model update after Bubble Tea has stopped.
		runErr = nil
	}
	runErr = errors.Join(runErr, evidence.ObservationError)
	if runErr != nil && !prooferr.AllErrorCauses(runErr, func(cause error) bool { return errors.Is(cause, tea.ErrInterrupted) }) {
		code = 1
	}
	return code, runErr
}

// PollInputHangup observes only Run's already-validated, borrowed input. The
// concrete poll edge lets faults be verified without closing or reusing its fd.
func PollInputHangup(input *os.File, poll func([]unix.PollFd, int) (int, error)) (bool, error) {
	if input == nil {
		return false, os.ErrInvalid
	}
	descriptor := input.Fd()
	if descriptor > math.MaxInt32 {
		return false, os.ErrInvalid
	}
	fds := []unix.PollFd{{Fd: int32(descriptor), Events: unix.POLLIN}}
	count, err := poll(fds, 0)
	runtime.KeepAlive(input)
	if err != nil {
		return false, fmt.Errorf("observe terminal input hangup: %w", err)
	}
	if fds[0].Revents&unix.POLLNVAL != 0 {
		return false, fmt.Errorf("observe terminal input hangup: %w", unix.EBADF)
	}
	return count > 0 && fds[0].Revents&unix.POLLHUP != 0, nil
}

func InputHangupError(err error, input *os.File) bool {
	if err == nil || input == nil {
		return false
	}
	var read *os.PathError
	if !errors.As(err, &read) || read == nil || read.Op != "read" || read.Path != input.Name() {
		return false
	}
	if !prooferr.AllErrorCauses(read.Err, func(cause error) bool { return errors.Is(cause, syscall.EIO) }) {
		return false
	}
	return onlyHangupCauses(err, read)
}

// onlyHangupCauses preserves every independent error joined to the known read
// failure. Bubble Tea wraps that exact cause together with ErrProgramKilled.
func onlyHangupCauses(err error, read *os.PathError) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !onlyHangupCauses(child, read) {
				return false
			}
		}
		return true
	}
	cause := errors.Unwrap(err)
	// Stop at the node owning this read, rather than an outer wrapper that
	// could also enclose an independent joined failure.
	if errors.Is(err, read) && !errors.Is(cause, read) {
		return true
	}
	if cause != nil {
		return onlyHangupCauses(cause, read)
	}
	return errors.Is(err, tea.ErrProgramKilled)
}

// PendingCode reports unfinished effects unless a stronger exit reason already applies.
func PendingCode(code, pending int) int {
	if pending > 0 && code == 0 {
		code = 3
	}
	if code == 3 && pending == 0 {
		code = 0
	}
	return code
}
