//go:build darwin

package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cpustat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/memstat"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostcpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostmemory"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestNativeDarwinMemoryIsTheVMPressureFlag(t *testing.T) {
	got := memstat.Read(context.Background())
	if !got.OK {
		t.Fatalf("memory unavailable: %s", got.Failure())
	}
	if out := hostmemory.VM(got.Value.VM); out.State == verdict.StateUnknown {
		t.Fatalf("kernel returned vm pressure %d, want 1, 2 or 4", got.Value.VM)
	}
}

func TestNativeDarwinHasNoCgroupMetrics(t *testing.T) {
	snap := newNativeObserver().observe(context.Background(), &resourceadmission.Target{Identity: "i", PID: 1})
	if !snap.Cgroup.Skipped() {
		t.Fatalf("cgroup = %+v, want not applicable", snap.Cgroup)
	}
}

// darwinCheckWindow bounds one native Check: its own four-second sampling
// budget plus slack for a slow kernel read, so a stuck read fails the test.
const darwinCheckWindow = checkBudget + 2*time.Second

type countingResolver struct{ calls int }

func (r *countingResolver) ResolveTarget(context.Context) (resourceadmission.Target, error) {
	r.calls++
	return resourceadmission.Target{Identity: "unused", PID: 1}, nil
}

func TestNativeDarwinCPUCountersAdvanceAcrossAPositiveInterval(t *testing.T) {
	first := cpustat.Read(context.Background())
	time.Sleep(sampleInterval)
	second := cpustat.Read(context.Background())
	if !first.OK || !second.OK {
		t.Fatalf("host cpu unreadable: %s then %s", first.Failure(), second.Failure())
	}
	if second.Value.Total <= first.Value.Total || second.Value.Busy < first.Value.Busy {
		t.Fatalf("counters did not advance over %v: %+v then %+v", sampleInterval, first.Value, second.Value)
	}
	if first.Value.Busy > first.Value.Total || second.Value.Busy > second.Value.Total {
		t.Fatalf("busy exceeds total: %+v then %+v", first.Value, second.Value)
	}
	out := hostcpu.Evaluate(first, second).Outcome
	if out.State != verdict.StateClear && out.State != verdict.StateHot {
		t.Fatalf("a real positive interval classified as %+v", out)
	}
	t.Logf("real %v interval: busy %0.3f of total %0.3f CPU seconds, outcome %d",
		sampleInterval, second.Value.Busy-first.Value.Busy, second.Value.Total-first.Value.Total, out.State)
}

func TestNativeDarwinCheckSamplesRealKernelReadsAndNeverResolvesATarget(t *testing.T) {
	rec := &tickRecorder{observer: newNativeObserver()}
	resolver := &countingResolver{}
	ctx, cancel := context.WithTimeout(context.Background(), darwinCheckWindow)
	defer cancel()
	started := time.Now()
	got, err := newChecker(rec, rec, checkBudget).Check(ctx, resolver)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("Check error = %v", err)
	}
	if elapsed > darwinCheckWindow {
		t.Fatalf("Check took %v, want it bounded by %v", elapsed, darwinCheckWindow)
	}
	if resolver.calls != 0 || got.Scope() != (resourceadmission.Scope{}) {
		t.Fatalf("resolver calls %d scope %+v, want no target on a platform without cgroups", resolver.calls, got.Scope())
	}
	requireHostMetricsOnly(t, got)
	if got.ObservedAt().IsZero() {
		t.Fatal("assessment carries no observation time")
	}
	requireDarwinTicks(t, rec, got)
	t.Logf("status %s pressures %v unavailable %v in %v over %d ticks", got.Status(), got.Pressures(), got.Unavailable(), elapsed, len(rec.snaps))
}

// requireHostMetricsOnly checks that every finding is a host metric and that
// the status matches the findings, without asserting the machine is healthy.
func requireHostMetricsOnly(t *testing.T, got resourceadmission.Assessment) {
	t.Helper()
	for _, p := range got.Pressures() {
		if p.Metric != resourceadmission.MetricHostCPU && p.Metric != resourceadmission.MetricHostMemory {
			t.Fatalf("pressure on %s, want host metrics only on macOS", p.Metric)
		}
	}
	for _, u := range got.Unavailable() {
		if u.Metric != resourceadmission.MetricHostCPU && u.Metric != resourceadmission.MetricHostMemory {
			t.Fatalf("warning on %s, want host metrics only on macOS", u.Metric)
		}
	}
	wantStatus := resourceadmission.StatusClear
	switch {
	case len(got.Pressures()) > 0:
		wantStatus = resourceadmission.StatusPressure
	case len(got.Unavailable()) > 0:
		wantStatus = resourceadmission.StatusUnknown
	}
	if got.Status() != wantStatus {
		t.Fatalf("status %s disagrees with pressures %v and warnings %v", got.Status(), got.Pressures(), got.Unavailable())
	}
}

// requireDarwinTicks checks the real counters behind the result. A critical
// kernel flag legitimately ends the check before any interval is sampled.
func requireDarwinTicks(t *testing.T, rec *tickRecorder, got resourceadmission.Assessment) {
	t.Helper()
	if len(rec.snaps) == 0 {
		if len(got.Pressures()) != 1 || got.Pressures()[0] != (resourceadmission.Pressure{Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisCritical}) {
			t.Fatalf("no tick was sampled but the result is %v", got.Pressures())
		}
		return
	}
	if len(rec.snaps) < 2 {
		t.Fatalf("sampled %d tick, want a baseline and at least one interval", len(rec.snaps))
	}
	for i, snap := range rec.snaps {
		requireKernelTick(t, i, snap)
		if i > 0 && snap.CPU.Value.Total <= rec.snaps[i-1].CPU.Value.Total {
			t.Fatalf("tick %d: cpu total %v did not advance past %v", i, snap.CPU.Value.Total, rec.snaps[i-1].CPU.Value.Total)
		}
	}
	for i, d := range rec.intervals() {
		if d < sampleInterval/2 {
			t.Fatalf("interval %d lasted %v, want about %v", i, d, sampleInterval)
		}
	}
}

// requireKernelTick checks one tick read the real CPU counters and the real
// kernel VM pressure flag, and no cgroup metric.
func requireKernelTick(t *testing.T, tick int, snap measurement.Snapshot) {
	t.Helper()
	if !snap.CPU.OK || !snap.Memory.OK || !snap.Cgroup.Skipped() {
		t.Fatalf("tick %d: cpu %v memory %v cgroup %+v", tick, snap.CPU.Failure(), snap.Memory.Failure(), snap.Cgroup)
	}
	if level := snap.Memory.Value.VM; level != measurement.VMPressureNormal && level != measurement.VMPressureWarning && level != measurement.VMPressureCritical {
		t.Fatalf("tick %d: kernel vm pressure flag %d, want 1, 2 or 4", tick, level)
	}
}
