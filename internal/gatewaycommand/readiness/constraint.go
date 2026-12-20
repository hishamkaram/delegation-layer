package readiness

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Constrain(noNew bool, transition nativeupgrade.NativeTransition, err error) (nativeupgrade.NativeTransition, error) {
	if !noNew {
		return transition, err
	}
	if err != nil {
		return nativeupgrade.NativeTransition{}, prooferr.Classify(task.ErrRequestConflict, err)
	}
	if transition.Pending || transition.HandoffNeeded {
		return nativeupgrade.NativeTransition{}, &RequiredError{}
	}
	return nativeupgrade.NativeTransition{}, nil
}

// Keep the known refusal as a typed leaf while preserving conflict identity.
type RequiredError struct{}

func (*RequiredError) Error() string {
	return "Native readiness requires inspection before this constrained upgrade can continue"
}

func (*RequiredError) DurabilityVerdict() {}

func (*RequiredError) Is(target error) bool { return target == task.ErrRequestConflict }

func RequiredOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		var refusal *RequiredError
		return errors.As(cause, &refusal)
	})
}
