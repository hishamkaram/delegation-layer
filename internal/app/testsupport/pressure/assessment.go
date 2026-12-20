package pressure

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func testClearAssessment(at time.Time) resourceadmission.Assessment {
	return resourceadmission.NewAssessment(at, resourceadmission.Scope{}, resourceadmission.Findings{})
}

func ClearNow() resourceadmission.Assessment { return testClearAssessment(time.Now()) }

func ClearStale() resourceadmission.Assessment {
	return testClearAssessment(time.Now().Add(-10 * time.Second))
}

func Unknown() resourceadmission.Assessment {
	return resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, resourceadmission.Findings{
		Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricHostCPU, Reason: resourceadmission.ReasonDeadline}},
		Advisories:  []resourceadmission.Advisory{resourceadmission.AdvisoryMemoryHighNear},
	})
}

// Memory confirms critical host memory while host CPU is
// missing: confirmed pressure must still refuse.
func Memory() resourceadmission.Assessment {
	return resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, resourceadmission.Findings{
		Pressures:   []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisCritical}},
		Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricHostCPU, Reason: resourceadmission.ReasonDeadline}},
	})
}

func Number(value float64) *float64 { return &value }

func CPUFindings() resourceadmission.Findings {
	return resourceadmission.Findings{
		Pressures: []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostCPU, Basis: resourceadmission.BasisSustained}},
		HostCPU: &resourceadmission.HostCPUDiagnostics{
			CounterUnit: resourceadmission.CPUCounterTicks, BusyThreshold: 0.95, RequiredStreak: 3,
			Intervals: []resourceadmission.HostCPUInterval{
				{ElapsedMilliseconds: 1000, BusyDelta: Number(95), TotalDelta: Number(100), BusyFraction: Number(0.95), Classification: resourceadmission.CPUIntervalHot},
				{ElapsedMilliseconds: 1002, BusyDelta: Number(198), TotalDelta: Number(200), BusyFraction: Number(0.99), Classification: resourceadmission.CPUIntervalHot},
				{ElapsedMilliseconds: 1001, BusyDelta: Number(297), TotalDelta: Number(300), BusyFraction: Number(0.99), Classification: resourceadmission.CPUIntervalHot},
			},
		},
	}
}

func CPU() resourceadmission.Assessment {
	return resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, CPUFindings())
}
