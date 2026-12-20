package streak

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroupmemory"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostcpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostmemory"
	guardlimits "github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/limits"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotacpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

// Evaluator folds the snapshots of one check into per-metric sequences. It
// lives only for that check.
type Evaluator struct {
	policy        resourceadmission.GuardPolicy
	hostCPU       track
	hostMemory    track
	cgroupCPU     track
	cgroupMemory  track
	memoryHighHit bool
	cgroupPath    string
	cpuIntervals  []resourceadmission.HostCPUInterval
}

func New(policy resourceadmission.GuardPolicy) Evaluator {
	return Evaluator{policy: policy}
}

func (e *Evaluator) CgroupPath() string { return e.cgroupPath }

// ConfirmCritical records a host-only precheck only if it confirms pressure.
func (e *Evaluator) ConfirmCritical(memory measurement.Reading[measurement.HostMemory]) bool {
	outcome := hostmemory.Classify(memory)
	if outcome.State != verdict.StateCritical {
		return false
	}
	e.hostMemory.record(outcome)
	return true
}

// Step folds one snapshot. prev is nil for the baseline. Memory is judged on
// each sample; CPU and PSI rates are judged over the interval since prev.
func (e *Evaluator) Step(prev *measurement.Snapshot, cur measurement.Snapshot) {
	if prev == nil {
		e.Expect(cur)
		e.hostMemory.baseline(e.memoryOutcome(hostmemory.Classify(cur.Memory)))
	} else {
		e.hostMemory.record(e.memoryOutcome(hostmemory.Classify(cur.Memory)))
	}
	if cur.Cgroup.OK {
		if e.cgroupPath == "" {
			e.cgroupPath = cur.Cgroup.Value.Path
		}
		e.memoryHighHit = !e.policy.DisableMemory && (e.memoryHighHit || cgroupmemory.HighNear(cur.Cgroup))
	}
	if prev == nil {
		return
	}
	elapsed := cur.At.Sub(prev.At)
	cpu := hostcpu.Evaluate(prev.CPU, cur.CPU)
	e.hostCPU.record(e.cpuOutcome(cpu.Outcome))
	if !e.policy.DisableCPU && cpu.Outcome.State != verdict.StateSkipped && len(e.cpuIntervals) < guardlimits.RequiredStreak {
		e.cpuIntervals = append(e.cpuIntervals, hostcpu.Interval(elapsed, cpu))
	}
	e.cgroupCPU.record(e.cpuOutcome(quotacpu.Group(prev.Cgroup, cur.Cgroup, elapsed)))
	e.cgroupMemory.record(e.memoryOutcome(cgroupmemory.Group(prev.Cgroup, cur.Cgroup, elapsed)))
}

// Expect registers every metric the platform provides so that a check cut
// short reports it unavailable instead of omitting it.
func (e *Evaluator) Expect(first measurement.Snapshot) {
	e.hostCPU.seen = !e.policy.DisableCPU && !first.CPU.Skipped()
	e.hostMemory.seen = !e.policy.DisableMemory && !first.Memory.Skipped()
	e.cgroupCPU.seen = !e.policy.DisableCPU && !first.Cgroup.Skipped()
	e.cgroupMemory.seen = !e.policy.DisableMemory && !first.Cgroup.Skipped()
}

// Pending reports whether any metric is hot but not yet confirmed.
func (e *Evaluator) Pending() bool {
	return e.hostCPU.pending() || e.hostMemory.pending() ||
		e.cgroupCPU.pending() || e.cgroupMemory.pending()
}

func (e *Evaluator) Confirmed() bool {
	return e.hostCPU.confirmed() || e.hostMemory.confirmed() ||
		e.cgroupCPU.confirmed() || e.cgroupMemory.confirmed()
}

// Expire marks every unfinished metric unavailable.
func (e *Evaluator) Expire(reason resourceadmission.Reason) {
	for _, m := range e.metrics() {
		m.track.expire(reason)
	}
}

// InvalidateTarget drops the target-specific metrics, including a confirmed
// pressure, because the target they were measured on can no longer be vouched
// for.
func (e *Evaluator) InvalidateTarget(reason resourceadmission.Reason) {
	e.cgroupCPU.invalidate(reason)
	e.cgroupMemory.invalidate(reason)
	e.memoryHighHit = false
}

type metricTrack struct {
	metric resourceadmission.Metric
	track  *track
}

func (e *Evaluator) metrics() []metricTrack {
	return []metricTrack{
		{resourceadmission.MetricHostCPU, &e.hostCPU},
		{resourceadmission.MetricHostMemory, &e.hostMemory},
		{resourceadmission.MetricCgroupCPU, &e.cgroupCPU},
		{resourceadmission.MetricCgroupMemory, &e.cgroupMemory},
	}
}

// Findings reports confirmed pressures, then unavailable metrics. A metric
// with a confirmed pressure is not also reported unavailable.
func (e *Evaluator) Findings(unit resourceadmission.CPUCounterUnit) resourceadmission.Findings {
	var f resourceadmission.Findings
	for _, m := range e.metrics() {
		switch {
		case m.track.critical:
			f.Pressures = append(f.Pressures, resourceadmission.Pressure{Metric: m.metric, Basis: resourceadmission.BasisCritical})
		case m.track.sustained:
			f.Pressures = append(f.Pressures, resourceadmission.Pressure{Metric: m.metric, Basis: resourceadmission.BasisSustained})
		case m.track.seen && m.track.unknown != "":
			f.Unavailable = append(f.Unavailable, resourceadmission.Unavailable{Metric: m.metric, Reason: m.track.unknown})
		}
	}
	if e.memoryHighHit {
		f.Advisories = append(f.Advisories, resourceadmission.AdvisoryMemoryHighNear)
	}
	if e.hostCPU.confirmed() {
		f.HostCPU = &resourceadmission.HostCPUDiagnostics{
			CounterUnit: unit, BusyThreshold: guardlimits.CPUBusyThreshold,
			RequiredStreak: guardlimits.RequiredStreak, Intervals: e.cpuIntervals,
		}
	}
	return f
}

func (e *Evaluator) cpuOutcome(value verdict.Outcome) verdict.Outcome {
	if e.policy.DisableCPU {
		return verdict.Skipped()
	}
	return value
}

func (e *Evaluator) memoryOutcome(value verdict.Outcome) verdict.Outcome {
	if e.policy.DisableMemory {
		return verdict.Skipped()
	}
	return value
}
