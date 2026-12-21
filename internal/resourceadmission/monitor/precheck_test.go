package monitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/resolvers"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/tickclock"
)

func criticalMemory() measurement.Reading[measurement.HostMemory] {
	return samplefixture.AvailableMemory(samplefixture.GiB/2 - 1)
}

func TestCriticalPrecheckDecidesBeforeResolverCPUMembershipOrCgroupReads(t *testing.T) {
	ticks := samplefixture.HealthySnapshots(4)
	ticks[0].Memory = criticalMemory()
	checker, obs, clk := newTestChecker(t, ticks)
	resolver := resolvers.Steady()
	got, err := checker.Check(context.Background(), resolver)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.Calls() != 0 || len(obs.targets) != 0 || obs.membershipCalls != 0 || len(clk.Sleeps()) != 0 || obs.memoryCalls != 1 {
		t.Fatalf("resolver %d observe %d membership %d sleeps %d memory %d, want only one memory read",
			resolver.Calls(), len(obs.targets), obs.membershipCalls, len(clk.Sleeps()), obs.memoryCalls)
	}
	if assessmentview.Pressures(got)[resourceadmission.MetricHostMemory] != resourceadmission.BasisCritical || len(got.Pressures()) != 1 {
		t.Fatalf("pressures = %v, want exactly critical host memory", got.Pressures())
	}
	if len(got.Unavailable()) != 0 {
		t.Fatalf("unavailable = %v, want skipped metrics not reported as missing", got.Unavailable())
	}
	if got.Status() != resourceadmission.StatusPressure {
		t.Fatalf("status = %s", got.Status())
	}
}

func TestNonCriticalPrecheckIsDiscardedAndTheBaselineFlowIsUnchanged(t *testing.T) {
	cases := map[string]measurement.Reading[measurement.HostMemory]{
		"hot":     samplefixture.AvailableMemory(samplefixture.GiB - 1),
		"unknown": measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable),
		"healthy": samplefixture.AvailableMemory(8 * samplefixture.GiB),
	}
	for name, precheck := range cases {
		t.Run(name, func(t *testing.T) {
			ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
			checker, obs, clk := newTestChecker(t, ticks)
			obs.precheck = &precheck
			got, err := checker.Check(context.Background(), resolvers.Steady())
			if err != nil {
				t.Fatal(err)
			}
			if assessmentview.Pressures(got)[resourceadmission.MetricHostCPU] != resourceadmission.BasisSustained || len(clk.Sleeps()) != 3 || len(obs.targets) != 4 {
				t.Fatalf("pressures = %v sleeps %d observations %d, want CPU to win after the unchanged sequence",
					got.Pressures(), len(clk.Sleeps()), len(obs.targets))
			}
			if len(got.Unavailable()) != 0 {
				t.Fatalf("unavailable = %v, want no stale warning from the discarded precheck", got.Unavailable())
			}
		})
	}
}

func TestFailedPrecheckThenHealthyMeasurementIsClean(t *testing.T) {
	checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(4))
	failed := measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable)
	obs.precheck = &failed
	got, err := checker.Check(context.Background(), nil)
	if err != nil || got.Status() != resourceadmission.StatusClear || len(got.Unavailable()) != 0 {
		t.Fatalf("status = %s unavailable = %v err = %v, want clear", got.Status(), got.Unavailable(), err)
	}
}

func TestPrecheckHotIsNotACountedWarningSample(t *testing.T) {
	low, ok := samplefixture.AvailableMemory(samplefixture.GiB-1), samplefixture.AvailableMemory(2*samplefixture.GiB)
	ticks := samplefixture.HealthySnapshots(4)
	for i, sample := range []measurement.Reading[measurement.HostMemory]{ok, low, low, ok} {
		ticks[i].Memory = sample
	}
	checker, obs, _ := newTestChecker(t, ticks)
	obs.precheck = &low
	got, err := checker.Check(context.Background(), nil)
	if err != nil || got.Status() != resourceadmission.StatusClear {
		t.Fatalf("status = %s err = %v, want two real hot intervals to stay clear", got.Status(), err)
	}
}

func TestPrecheckCancellationReturnsTheCallersError(t *testing.T) {
	for name, memory := range map[string]measurement.Reading[measurement.HostMemory]{"healthy": samplefixture.AvailableMemory(8 * samplefixture.GiB), "critical": criticalMemory()} {
		t.Run(name, func(t *testing.T) {
			ticks := samplefixture.HealthySnapshots(4)
			ticks[0].Memory = memory
			checker, obs, _ := newTestChecker(t, ticks)
			ctx, cancel := context.WithCancel(context.Background())
			obs.onMemory = cancel
			got, err := checker.Check(ctx, resolvers.Steady())
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if got.Status() != resourceadmission.StatusUnknown || len(got.Pressures()) != 0 {
				t.Fatalf("assessment = %+v, want the zero assessment with the error", got)
			}
		})
	}
}

func TestCriticalPrecheckSurvivesTheChecksOwnBudgetExpiring(t *testing.T) {
	ticks := samplefixture.HealthySnapshots(4)
	ticks[0].Memory = criticalMemory()
	obs := &fakeObserver{ticks: ticks, path: measurement.Observed(""), onMemory: func() { time.Sleep(30 * time.Millisecond) }}
	checker := newChecker(obs, tickclock.New(), time.Millisecond)
	got, err := checker.Check(context.Background(), nil)
	if err != nil || assessmentview.Pressures(got)[resourceadmission.MetricHostMemory] != resourceadmission.BasisCritical {
		t.Fatalf("pressures = %v err = %v, want the observed critical reading to stand", got.Pressures(), err)
	}
}
