package diagnosticfixture

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func Number(value float64) *float64 { return &value }

func HostCPU() *resourceadmission.HostCPUDiagnostics {
	return &resourceadmission.HostCPUDiagnostics{
		CounterUnit: resourceadmission.CPUCounterTicks, BusyThreshold: 0.95, RequiredStreak: 3,
		Intervals: []resourceadmission.HostCPUInterval{{
			ElapsedMilliseconds: 1000, BusyDelta: Number(95), TotalDelta: Number(100),
			BusyFraction: Number(0.95), Classification: resourceadmission.CPUIntervalHot,
		}},
	}
}
