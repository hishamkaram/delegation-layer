package receipt

import (
	"context"
	"errors"
	"os"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Result struct {
	ExitCode int    `json:"exit_code"`
	Exited   bool   `json:"exited"`
	Fault    string `json:"fault,omitempty"`
	Canceled bool   `json:"canceled,omitempty"`
	Expired  bool   `json:"expired,omitempty"`
}

type nativeCommandExitError struct{ code int }

func (e nativeCommandExitError) Error() string { return "native command exited unsuccessfully" }
func (e nativeCommandExitError) ExitCode() int { return e.code }
func (e nativeCommandExitError) Exited() bool  { return true }

func RecordedError(result Result) error {
	if result.ExitCode < -1 || (result.Exited && result.ExitCode < 0) || (!result.Exited && result.Fault == "" && !result.Canceled && !result.Expired) {
		return errors.New("invalid native command completion")
	}
	var resultErr error
	if result.Exited && result.ExitCode != 0 {
		resultErr = nativeCommandExitError{code: result.ExitCode}
	}
	if result.Fault != "" {
		resultErr = errors.Join(resultErr, errors.New(result.Fault))
	}
	if result.Canceled && (!result.Expired || result.Fault != "") {
		resultErr = errors.Join(resultErr, context.Canceled)
	}
	resultErr = errors.Join(resultErr, nativeDeadlineError(result))

	return resultErr
}

// ExitCode reports a proven callback exit only when no helper,
// cleanup, cancellation or transport failure accompanies that observation.
func ExitCode(err error) (int, bool) {
	if err == nil {
		return 0, true
	}
	code := -1
	valid := prooferr.AllErrorCauses(err, func(leaf error) bool {
		var exit nativeCommandExitError
		if !errors.As(leaf, &exit) || code >= 0 && code != exit.code {
			return false
		}
		code = exit.code
		return true
	})
	return code, valid && code >= 0
}

type nativeCommandTimeoutError struct{}

func (nativeCommandTimeoutError) Error() string        { return "native command exceeded its deadline" }
func (nativeCommandTimeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

// TimedOut requires a helper-reported expiry with successful
// teardown and no accompanying transport, owner or cleanup failure.
func TimedOut(err error) bool {
	if err == nil {
		return false
	}
	proven := false
	pure := prooferr.AllErrorCauses(err, func(leaf error) bool {
		var timeout nativeCommandTimeoutError
		if errors.As(leaf, &timeout) {
			proven = true
			return true
		}
		var callbackExit nativeCommandExitError
		if errors.As(leaf, &callbackExit) {
			return true
		}
		return errors.Is(leaf, context.DeadlineExceeded)
	})
	return pure && proven
}

func nativeDeadlineError(result Result) error {
	if !result.Expired {
		return nil
	}
	if result.Fault != "" {
		return context.DeadlineExceeded
	}
	return nativeCommandTimeoutError{}
}

func Observe(state *os.ProcessState, resultErr error) Result {
	result := Result{ExitCode: -1}
	if state != nil && state.Exited() {
		result.Exited, result.ExitCode = true, state.ExitCode()
	}
	if resultErr == nil {
		return result
	}
	exits := 0
	pureExit := prooferr.AllErrorCauses(resultErr, func(leaf error) bool {
		var exit *exec.ExitError
		if !errors.As(leaf, &exit) || !exit.Exited() || exit.ExitCode() != result.ExitCode {
			return false
		}
		exits++
		return true
	})
	if pureExit && exits == 1 && result.Exited {
		return result
	}
	message := []rune(resultErr.Error())
	result.Fault = string(message[:min(len(message), 2048)])
	result.Canceled, result.Expired = errors.Is(resultErr, context.Canceled), errors.Is(resultErr, context.DeadlineExceeded)
	return result
}

// ExpectedTimeout distinguishes the worker's finite deadline from helper
// or cleanup faults. It never interprets arbitrary error text.
func ExpectedTimeout(err error) bool {
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, budgetctx.ErrExpiredBeforeStart) {
		return false
	}
	return prooferr.AllErrorCauses(err, func(leaf error) bool {
		if errors.Is(leaf, context.DeadlineExceeded) || errors.Is(leaf, context.Canceled) || errors.Is(leaf, budgetctx.ErrExpiredBeforeStart) {
			return true
		}
		var exit nativeCallbackWaitError
		return errors.As(leaf, &exit)
	})
}

// Keep callback Wait errors distinct from command-owner and cleanup errors.
// As preserves the ordinary native exit contract without erasing this origin.
type nativeCallbackWaitError struct{ exit *exec.ExitError }

func (e nativeCallbackWaitError) Error() string      { return "native callback exited unsuccessfully" }
func (e nativeCallbackWaitError) As(target any) bool { return errors.As(e.exit, target) }
func CallbackWaitError(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nativeCallbackWaitError{exit: exit}
	}
	return err
}
