package coverage

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

// Pair validates that two cgroup readings describe the same target over
// a positive interval. When they do not, the returned outcome says why and
// the bool is false.
func Pair(prev, cur measurement.Reading[measurement.CgroupSample], elapsed time.Duration) (verdict.Outcome, bool) {
	switch {
	case cur.Skipped() || prev.Skipped():
		return verdict.Skipped(), false
	case !cur.OK:
		return verdict.Unknown(cur.Failure()), false
	case !prev.OK:
		return verdict.Unknown(prev.Failure()), false
	case prev.Value.Path != cur.Value.Path || len(prev.Value.Levels) != len(cur.Value.Levels):
		return verdict.Unknown(resourceadmission.ReasonTargetChanged), false
	case elapsed.Microseconds() <= 0:
		return verdict.Unknown(resourceadmission.ReasonNoElapsedTime), false
	}
	return verdict.Clear(), true
}

// Annotate keeps a gap visible when limits above the visible mount cannot
// be observed: a clear result becomes clear with scope_unresolved.
func Annotate(o verdict.Outcome, sample measurement.CgroupSample) verdict.Outcome {
	if sample.HiddenAncestors && o.State == verdict.StateClear && o.Reason == "" {
		o.Reason = resourceadmission.ReasonScopeUnresolved
	}
	return o
}
