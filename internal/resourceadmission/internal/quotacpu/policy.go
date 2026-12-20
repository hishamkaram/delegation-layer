package quotacpu

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/coverage"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	guardlimits "github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/limits"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func Group(prev, cur measurement.Reading[measurement.CgroupSample], elapsed time.Duration) verdict.Outcome {
	if bad, ok := coverage.Pair(prev, cur, elapsed); !ok {
		return bad
	}
	outcomes := make([]verdict.Outcome, len(cur.Value.Levels))
	for i, level := range cur.Value.Levels {
		outcomes[i] = Level(prev.Value.Levels[i].CPU, level.CPU, elapsed)
	}
	return coverage.Annotate(verdict.Any(outcomes), cur.Value)
}

// Capacity is the CPU count a level may use: the smaller of its quota and
// its cpuset. It is false for an unconstrained level.
func Capacity(c measurement.LevelCPU) (float64, bool) {
	switch {
	case c.HasQuota && c.CPUSetCPUs > 0:
		return min(c.QuotaCPUs, float64(c.CPUSetCPUs)), true
	case c.HasQuota:
		return c.QuotaCPUs, true
	case c.CPUSetCPUs > 0:
		return float64(c.CPUSetCPUs), true
	}
	return 0, false
}

// Level pairs the level's own usage, which includes every sibling
// of the target below it, with the level's own capacity.
func Level(prev, cur measurement.Reading[measurement.LevelCPU], elapsed time.Duration) verdict.Outcome {
	if !cur.OK {
		return verdict.Unknown(cur.Failure())
	}
	capacity, constrained := Capacity(cur.Value)
	if !constrained {
		return verdict.Clear()
	}
	if capacity <= 0 {
		return verdict.Unknown(resourceadmission.ReasonMalformed)
	}
	if !prev.OK {
		return verdict.Unknown(prev.Failure())
	}
	// The usage delta can only be judged against one capacity. A changed
	// effective capacity leaves part of the interval measured against
	// another limit; a proportional period change or a cpuset change behind
	// an unchanged bottleneck yields the same capacity and is not a change.
	if prevCapacity, wasConstrained := Capacity(prev.Value); !wasConstrained || prevCapacity != capacity {
		return verdict.Unknown(resourceadmission.ReasonTargetChanged)
	}
	if cur.Value.UsageUS < prev.Value.UsageUS {
		return verdict.Unknown(resourceadmission.ReasonCounterReset)
	}
	used := float64(cur.Value.UsageUS - prev.Value.UsageUS)
	available := float64(elapsed.Microseconds()) * capacity
	return verdict.FromBool(used/available >= guardlimits.CPUBusyThreshold)
}
