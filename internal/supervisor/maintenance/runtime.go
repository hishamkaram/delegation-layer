package maintenance

import (
	"errors"
)

var ErrRuntimeQuiescenceBusy = errors.New("private runtime is not quiescent")

// RuntimeMaintenanceError identifies the canonical resource that blocks
// maintenance without parsing formatted error text or exposing a pathname.
type RuntimeMaintenanceError struct {
	Kind  string
	ID    string
	Cause error
}

func (e *RuntimeMaintenanceError) Error() string {
	return "runtime maintenance " + e.Kind + " " + e.ID + ": " + e.Cause.Error()
}
func (e *RuntimeMaintenanceError) Unwrap() error { return e.Cause }
