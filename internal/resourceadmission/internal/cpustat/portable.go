//go:build !linux

package cpustat

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"

	"github.com/shirou/gopsutil/v4/cpu"
)

const Unit = resourceadmission.CPUCounterSeconds

// Read reads the cumulative host CPU times. It never computes a
// percentage: gopsutil's Percent keeps package-global history. Linux does not
// use gopsutil's cpu package because its import-time init reads the inherited
// HOST_PROC/stat before main.
func Read(ctx context.Context) measurement.Reading[measurement.CPUCounters] {
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(times) != 1 {
		return measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable)
	}
	return measurement.Observed(countersFrom(times[0]))
}

// countersFrom sums the exclusive CPU states. Guest time is already counted
// in user time on Linux, so it is left out; idle and iowait are not busy.
func countersFrom(t cpu.TimesStat) measurement.CPUCounters {
	total := t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
	return measurement.CPUCounters{Busy: total - t.Idle - t.Iowait, Total: total}
}
