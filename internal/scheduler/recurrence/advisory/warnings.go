package advisory

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/grammar"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence/timezone"
)

// Warning is a bounded policy advisory, not a prediction of future zone rules.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Warnings describes omission policy for an already validated definition. It
// performs no recurrence scan, reads no clock, and never predicts future laws.
func Warnings(expression, zone string) []Warning {
	if err := grammar.Validate(expression); err != nil {
		return nil
	}
	location, err := timezone.Named(zone)
	if err != nil {
		return nil
	}
	warnings := []Warning{{
		Code:    "calendar_omission",
		Message: "Nonexistent calendar dates are skipped; February 29 occurs only in leap years.",
	}}
	start, end := time.Unix(0, 0).In(location).ZoneBounds()
	if !start.IsZero() || !end.IsZero() {
		warnings = append(warnings, Warning{
			Code:    "timezone_omission",
			Message: "Zone rules may omit or repeat local minutes: missing minutes are skipped and repeated minutes use the first occurrence. This is not a prediction of future transitions.",
		})
	}
	return warnings
}
