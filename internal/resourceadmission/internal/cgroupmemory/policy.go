package cgroupmemory

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/coverage"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/reserve"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

const (
	// psiStallThreshold is the share of an interval the target must have
	// stalled on memory for cgroup memory pressure to count.
	psiStallThreshold = 0.01
)

// Group is hot only when some constrained level has low
// estimated headroom AND the target's own memory PSI stalled for at least 1%
// of the interval. Ancestor or sibling PSI never counts. When any level is
// constrained or unreadable, missing PSI stays visible even if headroom is
// ample; when nothing is constrained PSI is irrelevant.
func Group(prev, cur measurement.Reading[measurement.CgroupSample], elapsed time.Duration) verdict.Outcome {
	if bad, ok := coverage.Pair(prev, cur, elapsed); !ok {
		return bad
	}
	outcomes := make([]verdict.Outcome, len(cur.Value.Levels))
	constrained := false
	for i, level := range cur.Value.Levels {
		outcomes[i] = levelMemoryOutcome(level.Memory)
		constrained = constrained || !level.Memory.OK || level.Memory.Value.Max.Set
	}
	if !constrained {
		return coverage.Annotate(verdict.Clear(), cur.Value)
	}
	psi := PSI(prev.Value.PSIStallUS, cur.Value.PSIStallUS, elapsed)
	return coverage.Annotate(verdict.All(verdict.Any(outcomes), psi), cur.Value)
}

// levelMemoryOutcome is hot when the level has a hard limit and its estimated
// headroom is under the reserve for that limit.
func levelMemoryOutcome(r measurement.Reading[measurement.LevelMemory]) verdict.Outcome {
	if !r.OK {
		return verdict.Unknown(r.Failure())
	}
	if !r.Value.Max.Set {
		return verdict.Clear()
	}
	return verdict.FromBool(HeadroomLow(r.Value.Max.Bytes, r.Value.WorkingSet))
}

func HeadroomLow(limitBytes, workingSet uint64) bool {
	var headroom uint64
	if workingSet < limitBytes {
		headroom = limitBytes - workingSet
	}
	return headroom < reserve.Bytes(limitBytes)
}

func PSI(prev, cur measurement.Reading[uint64], elapsed time.Duration) verdict.Outcome {
	if !cur.OK {
		return verdict.Unknown(cur.Failure())
	}
	if !prev.OK {
		return verdict.Unknown(prev.Failure())
	}
	if cur.Value < prev.Value {
		return verdict.Unknown(resourceadmission.ReasonCounterReset)
	}
	if elapsed.Microseconds() <= 0 {
		return verdict.Unknown(resourceadmission.ReasonNoElapsedTime)
	}
	stalled := float64(cur.Value - prev.Value)
	return verdict.FromBool(stalled/float64(elapsed.Microseconds()) >= psiStallThreshold)
}

// HighNear reports whether any level's working-set estimate is within
// the reserve of memory.high. memory.high only throttles, so this is advisory.
func HighNear(r measurement.Reading[measurement.CgroupSample]) bool {
	if !r.OK {
		return false
	}
	for _, level := range r.Value.Levels {
		if level.Memory.OK && level.Memory.Value.High.Set &&
			HeadroomLow(level.Memory.Value.High.Bytes, level.Memory.Value.WorkingSet) {
			return true
		}
	}
	return false
}
