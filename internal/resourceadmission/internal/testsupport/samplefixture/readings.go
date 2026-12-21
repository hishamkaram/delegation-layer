package samplefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
)

const GiB = uint64(1) << 30

// CPUSeries builds cumulative CPU readings: a zero baseline then one reading
// per busy share, each advancing the total by 100 seconds.
func CPUSeries(shares ...float64) []measurement.Reading[measurement.CPUCounters] {
	out := []measurement.Reading[measurement.CPUCounters]{measurement.Observed(measurement.CPUCounters{})}
	var total, busy float64
	for _, share := range shares {
		total += 100
		busy += 100 * share
		out = append(out, measurement.Observed(measurement.CPUCounters{Busy: busy, Total: total}))
	}
	return out
}

func AvailableMemory(available uint64) measurement.Reading[measurement.HostMemory] {
	return measurement.Observed(measurement.HostMemory{Source: measurement.MemorySourceAvailable, Total: 16 * GiB, Available: available})
}

func VMMemory(level measurement.VMPressure) measurement.Reading[measurement.HostMemory] {
	return measurement.Observed(measurement.HostMemory{Source: measurement.MemorySourceVMPressure, VM: level})
}

// HealthySnapshots returns n snapshots with idle CPU and ample memory and no
// cgroup on the platform.
func HealthySnapshots(n int) []measurement.Snapshot {
	cpus := CPUSeries(make([]float64, n-1)...)
	ticks := make([]measurement.Snapshot, n)
	for i := range ticks {
		ticks[i] = measurement.Snapshot{
			CPU:    cpus[i],
			Memory: AvailableMemory(8 * GiB),
			Cgroup: measurement.NotApplicable[measurement.CgroupSample](),
		}
	}
	return ticks
}

const (
	Path = "/system.slice/job.scope"
	// OnePercentStall is 1% of a one-second interval in microseconds.
	OnePercentStall = 10_000
	CPUSecond       = 1_000_000
)

// MemoryLevel is a level with a hard limit and a working-set estimate.
func MemoryLevel(maxBytes, workingSet uint64) measurement.CgroupLevel {
	return measurement.CgroupLevel{
		Path:   "level",
		Memory: measurement.Observed(measurement.LevelMemory{Max: measurement.Limit{Bytes: maxBytes, Set: true}, WorkingSet: workingSet}),
		CPU:    measurement.Observed(measurement.LevelCPU{}),
	}
}

// QuotaLevel is a level with a CPU quota and cumulative usage.
func QuotaLevel(cpus float64, usageUS uint64) measurement.CgroupLevel {
	return measurement.CgroupLevel{
		Path:   "level",
		Memory: measurement.Observed(measurement.LevelMemory{}),
		CPU:    measurement.Observed(measurement.LevelCPU{QuotaCPUs: cpus, HasQuota: true, UsageUS: usageUS}),
	}
}

func CgroupAt(psi measurement.Reading[uint64], levels ...measurement.CgroupLevel) measurement.Reading[measurement.CgroupSample] {
	return measurement.Observed(measurement.CgroupSample{Path: Path, PSIStallUS: psi, Levels: levels})
}

// WithCgroup sets one cgroup reading per tick.
func WithCgroup(ticks []measurement.Snapshot, samples ...measurement.Reading[measurement.CgroupSample]) []measurement.Snapshot {
	for i := range ticks {
		ticks[i].Cgroup = samples[i]
	}
	return ticks
}

func PSISeries(step uint64) []measurement.Reading[uint64] {
	out := make([]measurement.Reading[uint64], 4)
	for i := range out {
		out[i] = measurement.Observed(uint64(i) * step)
	}
	return out
}

func MemoryTicks(psi []measurement.Reading[uint64], workingSet func(tick int) uint64) []measurement.Snapshot {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	for i := range samples {
		samples[i] = CgroupAt(psi[i], MemoryLevel(2*GiB, workingSet(i)))
	}
	return WithCgroup(HealthySnapshots(4), samples...)
}

func Constant(v uint64) func(int) uint64 { return func(int) uint64 { return v } }

func WithCPU(ticks []measurement.Snapshot, cpus []measurement.Reading[measurement.CPUCounters]) []measurement.Snapshot {
	for i := range ticks {
		ticks[i].CPU = cpus[i]
	}
	return ticks
}
