package interactionmode

import (
	"fmt"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// DefaultGuidance tells a caller how to start the ordinary task instead.
const DefaultGuidance = "the provider's default is interactive; pass --interactive=false to start an ordinary task"

// DefaultRefusedError reports a request that only the provider's interactive
// default makes unsupported. The task is refused, never started as ordinary.
type DefaultRefusedError struct{ cause error }

func (e *DefaultRefusedError) Error() string { return fmt.Sprintf("%v; %s", e.cause, DefaultGuidance) }

func (e *DefaultRefusedError) Unwrap() error { return e.cause }

// CheckDefault validates a request whose interactive mode came from the
// provider's default. It returns DefaultRefusedError when the same request
// would be accepted as ordinary, and the validator's own error otherwise.
func CheckDefault(request taskspec.TaskRecord, validate func(taskspec.TaskRecord) error) error {
	err := validate(request)
	if err == nil {
		return nil
	}
	request.RequestedConfig.Interactive = false
	if validate(request) != nil {
		return err
	}
	return &DefaultRefusedError{cause: err}
}
