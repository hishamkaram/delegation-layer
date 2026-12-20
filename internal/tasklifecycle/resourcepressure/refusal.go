package resourcepressure

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ErrResourcePressure marks a fresh admission refused because resource
// pressure was confirmed. ResourcePressureRefusal is the classifier.
var ErrResourcePressure = errors.New("resource pressure refused new work")

// ResourcePressureError carries the confirmed pressure behind a refusal.
type ResourcePressureError struct {
	pressure resourceadmission.Pressure
}

func (e *ResourcePressureError) Error() string {
	return fmt.Sprintf("%v: %s %s", ErrResourcePressure, e.pressure.Metric, e.pressure.Basis)
}

func (e *ResourcePressureError) Unwrap() error { return ErrResourcePressure }

// ResourcePressureRefusal reports the refused pressure only when every cause
// of err is that refusal. A refusal joined with a close, cleanup, or any
// other fault is an ordinary failure, so it never inherits retry guidance.
func ResourcePressureRefusal(err error) (resourceadmission.Pressure, bool) {
	if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrResourcePressure) }) {
		return resourceadmission.Pressure{}, false
	}
	var refusal *ResourcePressureError
	if !errors.As(err, &refusal) {
		return resourceadmission.Pressure{}, false
	}
	return refusal.pressure, true
}

// FromAssessment refuses only an assessment with confirmed pressure.
func FromAssessment(assessment resourceadmission.Assessment) error {
	if assessment.Status() != resourceadmission.StatusPressure {
		return nil
	}
	return &ResourcePressureError{pressure: assessment.Pressures()[0]}
}
