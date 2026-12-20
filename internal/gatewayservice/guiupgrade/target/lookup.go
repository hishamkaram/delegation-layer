package target

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type TargetKind string

const (
	TargetUnavailable TargetKind = "unavailable"
	TargetChanged     TargetKind = "changed"
)

// TargetError retains lookup identity without exposing private paths.
// Is keeps this as a typed leaf for whole-graph projection, unlike Unwrap.
type TargetError struct {
	kind  TargetKind
	cause error
}

func NewTargetError(kind TargetKind, cause error) error {
	switch kind {
	case TargetUnavailable, TargetChanged:
		return &TargetError{kind: kind, cause: cause}
	default:
		return servicedef.ErrConfiguration
	}
}

func (e *TargetError) Error() string {
	switch e.kind {
	case TargetUnavailable:
		return "The selected GUI upgrade executable could not be located or validated."
	case TargetChanged:
		return "The selected GUI upgrade executable no longer resolves to its recorded path."
	default:
		return "GUI upgrade target validation failed"
	}
}

func (e *TargetError) Is(target error) bool {
	return target == guiupgrade.ErrRecord || errors.Is(e.cause, target)
}

// TargetFailureKind recognizes one consistent lookup/comparison kind;
// independent joined record, context, I/O or cleanup faults keep their routing.
func TargetFailureKind(err error) (TargetKind, bool) {
	var first *TargetError
	if !errors.As(err, &first) || first == nil {
		return "", false
	}
	switch first.kind {
	case TargetUnavailable, TargetChanged:
	default:
		return "", false
	}
	if !prooferr.AllErrorCauses(err, func(cause error) bool {
		var failure *TargetError
		return errors.As(cause, &failure) && failure != nil && failure.kind == first.kind
	}) {
		return "", false
	}
	return first.kind, true
}
