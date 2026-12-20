package verdict

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

// State is the verdict for one metric at one sample or interval.
// The zero value is unknown so an unset outcome is never healthy.
type State int

const (
	StateUnknown State = iota
	StateClear
	StateHot
	StateCritical
	StateSkipped
)

// Outcome carries the unavailable part of the evidence even when a known
// clear component ruled out pressure.
type Outcome struct {
	State  State
	Reason resourceadmission.Reason
}

func Clear() Outcome    { return Outcome{State: StateClear} }
func Hot() Outcome      { return Outcome{State: StateHot} }
func Critical() Outcome { return Outcome{State: StateCritical} }
func Skipped() Outcome  { return Outcome{State: StateSkipped} }
func Unknown(reason resourceadmission.Reason) Outcome {
	return Outcome{State: StateUnknown, Reason: reason}
}

func FromBool(hot bool) Outcome {
	if hot {
		return Hot()
	}
	return Clear()
}

// Any is hot when any outcome is hot, else unknown when any is unknown
// (the first reason wins), else clear.
func Any(outcomes []Outcome) Outcome {
	result := Clear()
	for _, o := range outcomes {
		switch o.State {
		case StateHot:
			return Hot()
		case StateUnknown:
			if result.State == StateClear {
				result = o
			}
		case StateClear, StateCritical, StateSkipped:
		}
	}
	return result
}

// All is clear when either side is known clear, hot when both are hot, else
// unknown. A missing side stays visible as the clear outcome's reason.
func All(a, b Outcome) Outcome {
	switch {
	case a.State == StateClear && b.State == StateUnknown:
		return Outcome{State: StateClear, Reason: b.Reason}
	case b.State == StateClear && a.State == StateUnknown:
		return Outcome{State: StateClear, Reason: a.Reason}
	case a.State == StateClear || b.State == StateClear:
		return Clear()
	case a.State == StateUnknown:
		return a
	case b.State == StateUnknown:
		return b
	default:
		return Hot()
	}
}
