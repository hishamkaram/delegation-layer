package measurement

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

// Reading is one metric reading: a value, an unavailability reason, or
// not-applicable on this platform. The zero value is unavailable, never a
// healthy zero.
type Reading[T any] struct {
	Value  T
	reason resourceadmission.Reason
	OK     bool
}

func Observed[T any](value T) Reading[T] { return Reading[T]{Value: value, OK: true} }

func Unobserved[T any](reason resourceadmission.Reason) Reading[T] { return Reading[T]{reason: reason} }

func NotApplicable[T any]() Reading[T] {
	return Reading[T]{reason: resourceadmission.ReasonNotApplicable}
}

func (r Reading[T]) Skipped() bool { return !r.OK && r.reason == resourceadmission.ReasonNotApplicable }

// Failure is the reason of an unavailable reading.
func (r Reading[T]) Failure() resourceadmission.Reason {
	if r.reason == "" {
		return resourceadmission.ReasonUnreadable
	}
	return r.reason
}

// Snapshot is everything one sampling tick observed.
type Snapshot struct {
	At     time.Time
	CPU    Reading[CPUCounters]
	Memory Reading[HostMemory]
	Cgroup Reading[CgroupSample]
}

// CPUCounters are cumulative busy and total CPU time in one platform unit:
// clock ticks (jiffies) on Linux, seconds elsewhere. Only their ratio over an
// interval is used.
type CPUCounters struct {
	Busy  float64
	Total float64
}

type MemorySource int

const (
	MemorySourceAvailable MemorySource = iota
	MemorySourceVMPressure
)

// VMPressure is the native macOS VM pressure flag.
type VMPressure uint32

const (
	VMPressureNormal   VMPressure = 1
	VMPressureWarning  VMPressure = 2
	VMPressureCritical VMPressure = 4
)

// HostMemory is one host memory observation; source selects the fields that
// are meaningful.
type HostMemory struct {
	Source    MemorySource
	Total     uint64
	Available uint64
	VM        VMPressure
}

// Limit is an optional byte limit; a zero value is "not set", not zero bytes.
type Limit struct {
	Bytes uint64
	Set   bool
}

// CgroupSample is the target cgroup and its ancestor chain at one tick.
type CgroupSample struct {
	Path string
	// PSIStallUS is the cumulative memory PSI "some" total of the target
	// cgroup itself, in microseconds.
	PSIStallUS Reading[uint64]
	// Levels runs from the target cgroup up to and including the cgroup
	// root visible in this namespace.
	Levels []CgroupLevel
	// HiddenAncestors is set when limits above the observed levels cannot be
	// seen: the visible mount starts below the namespace root, or the chain
	// was cut at maxObservedAncestors.
	HiddenAncestors bool
}

type CgroupLevel struct {
	Path   string
	Memory Reading[LevelMemory]
	CPU    Reading[LevelCPU]
}

// LevelMemory holds one cgroup level's memory limits and, when a limit is
// set, a working-set estimate. The estimate is memory.current minus
// inactive_file; it is not guaranteed reclaimable or free.
type LevelMemory struct {
	Max        Limit
	High       Limit
	WorkingSet uint64
}

// LevelCPU holds one cgroup level's CPU capacity and cumulative usage. The
// usage counts every descendant, including siblings of the target. UsageUS is
// read only when the level has a quota or a cpuset.
type LevelCPU struct {
	QuotaCPUs  float64
	HasQuota   bool
	CPUSetCPUs int
	UsageUS    uint64
}
