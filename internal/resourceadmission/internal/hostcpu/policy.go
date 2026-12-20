package hostcpu

import (
	"math"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	guardlimits "github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/limits"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

type Evaluation struct {
	Outcome      verdict.Outcome
	BusyDelta    *float64
	TotalDelta   *float64
	BusyFraction *float64
}

// Evaluate derives the decision and its evidence together from the
// same sample pair. No consumer re-reads counters or re-evaluates pressure.
func Evaluate(prev, cur measurement.Reading[measurement.CPUCounters]) Evaluation {
	if cur.Skipped() || prev.Skipped() {
		return Evaluation{Outcome: verdict.Skipped()}
	}
	if !cur.OK {
		return Evaluation{Outcome: verdict.Unknown(cur.Failure())}
	}
	if !prev.OK {
		return Evaluation{Outcome: verdict.Unknown(prev.Failure())}
	}
	if !validCounters(prev.Value) || !validCounters(cur.Value) {
		return Evaluation{Outcome: verdict.Unknown(resourceadmission.ReasonMalformed)}
	}
	busy := cur.Value.Busy - prev.Value.Busy
	total := cur.Value.Total - prev.Value.Total
	result := Evaluation{BusyDelta: &busy, TotalDelta: &total}
	switch {
	case busy < 0 || total < 0:
		result.Outcome = verdict.Unknown(resourceadmission.ReasonCounterReset)
	case total == 0:
		result.Outcome = verdict.Unknown(resourceadmission.ReasonNoElapsedTime)
	case busy > total:
		result.Outcome = verdict.Unknown(resourceadmission.ReasonMalformed)
	default:
		fraction := busy / total
		result.BusyFraction = &fraction
		result.Outcome = verdict.FromBool(fraction >= guardlimits.CPUBusyThreshold)
	}
	return result
}

// validCounters rejects readings no kernel counter can produce.
func validCounters(c measurement.CPUCounters) bool {
	finite := !math.IsNaN(c.Busy) && !math.IsInf(c.Busy, 0) && !math.IsNaN(c.Total) && !math.IsInf(c.Total, 0)
	return finite && c.Busy >= 0 && c.Busy <= c.Total
}
