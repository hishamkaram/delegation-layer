package monitor

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cpustat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/streak"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/resolvers"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
)

func TestGuardSelectionOnlyReportsEnabledPressure(t *testing.T) {
	cases := []struct {
		name     string
		policy   resourceadmission.GuardPolicy
		want     []resourceadmission.Pressure
		disabled []string
	}{
		{"default", resourceadmission.GuardPolicy{}, []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostCPU, Basis: resourceadmission.BasisSustained}, {Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisSustained}}, nil},
		{"CPU off", resourceadmission.GuardPolicy{DisableCPU: true}, []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisSustained}}, []string{"cpu"}},
		{"memory off", resourceadmission.GuardPolicy{DisableMemory: true}, []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostCPU, Basis: resourceadmission.BasisSustained}}, []string{"memory"}},
		{"both off", resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}, nil, []string{"cpu", "memory"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(.99, .99, .99))
			for i := range ticks {
				ticks[i].Memory = samplefixture.AvailableMemory(samplefixture.GiB - 1)
			}
			checker, _, _ := newTestChecker(t, ticks)
			checker.policy = tc.policy
			got, err := checker.Check(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Pressures(), tc.want) || !reflect.DeepEqual(got.DisabledGuards(), tc.disabled) || got.Policy() != tc.policy {
				t.Fatalf("policy=%+v pressures=%v disabled=%v", got.Policy(), got.Pressures(), got.DisabledGuards())
			}
			if len(got.Unavailable()) != 0 {
				t.Fatalf("disabled metrics unavailable: %v", got.Unavailable())
			}
		})
	}
}

func TestBothDisabledSkipsScopeAndHonorsCancellation(t *testing.T) {
	checker, obs, clk := newTestChecker(t, nil)
	checker.policy = resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}
	resolver := resolvers.Func(func(context.Context) (resourceadmission.Target, error) {
		t.Fatal("disabled guards resolved target")
		return resourceadmission.Target{}, nil
	})
	if _, err := checker.Check(t.Context(), resolver); err != nil {
		t.Fatal(err)
	}
	if _, err := checker.Scope(t.Context(), resolver); err != nil {
		t.Fatal(err)
	}
	if obs.memoryCalls != 0 || obs.membershipCalls != 0 || len(obs.targets) != 0 || len(clk.Sleeps()) != 0 {
		t.Fatal("disabled guards observed resources")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := checker.Check(ctx, resolver); !errors.Is(err, context.Canceled) {
		t.Fatalf("Check cancellation=%v", err)
	}
	if _, err := checker.Scope(ctx, resolver); !errors.Is(err, context.Canceled) {
		t.Fatalf("Scope cancellation=%v", err)
	}
}

func TestDisabledHostReadersAreNotInvoked(t *testing.T) {
	for _, policy := range []resourceadmission.GuardPolicy{{DisableCPU: true}, {DisableMemory: true}} {
		cpuReads, memoryReads := 0, 0
		observer := composedObserver{
			cpu: func(context.Context) measurement.Reading[measurement.CPUCounters] {
				cpuReads++
				return measurement.Observed(measurement.CPUCounters{})
			},
			memory: func(context.Context) measurement.Reading[measurement.HostMemory] {
				memoryReads++
				return samplefixture.AvailableMemory(2 * samplefixture.GiB)
			},
			cgroup: func(*resourceadmission.Target) measurement.Reading[measurement.CgroupSample] {
				return measurement.NotApplicable[measurement.CgroupSample]()
			}, cgroupPath: func(resourceadmission.Target) measurement.Reading[string] { return measurement.NotApplicable[string]() },
		}.withPolicy(policy)
		observer.observe(t.Context(), nil)
		observer.hostMemory(t.Context())
		if cpuReads != boolCount(!policy.DisableCPU) || memoryReads != 2*boolCount(!policy.DisableMemory) {
			t.Fatalf("policy=%+v reads CPU=%d memory=%d", policy, cpuReads, memoryReads)
		}
	}
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestDisabledTracksDoNotBecomeUnavailableBeforeBaseline(t *testing.T) {
	checker, _, _ := newTestChecker(t, nil)
	checker.policy = resourceadmission.GuardPolicy{DisableCPU: true}
	r := run{checker: checker, eval: streak.New(checker.policy)}
	r.eval.Expect(r.unsampled())
	r.eval.Expire(resourceadmission.ReasonDeadline)
	got := checker.assessment(resourceadmission.Scope{}, r.eval.Findings(cpustat.Unit))
	for _, u := range got.Unavailable() {
		if u.Metric == resourceadmission.MetricHostCPU || u.Metric == resourceadmission.MetricCgroupCPU {
			t.Fatalf("disabled CPU deadline warning=%v", got.Unavailable())
		}
	}
	if len(got.Unavailable()) != 2 {
		t.Fatalf("enabled memory deadline findings=%v", got.Unavailable())
	}
}

func TestGuardSelectionFiltersSharedCgroupReadAndAdvisory(t *testing.T) {
	samples := make([]measurement.Reading[measurement.CgroupSample], 4)
	for i := range samples {
		level := samplefixture.MemoryLevel(2*samplefixture.GiB, 2*samplefixture.GiB-100<<20)
		level.CPU = measurement.Observed(measurement.LevelCPU{QuotaCPUs: 1, HasQuota: true, UsageUS: uint64(i) * samplefixture.CPUSecond})
		memory := level.Memory.Value
		memory.High = measurement.Limit{Bytes: samplefixture.GiB, Set: true}
		level.Memory = measurement.Observed(memory)
		samples[i] = samplefixture.CgroupAt(measurement.Observed(uint64(i)*samplefixture.OnePercentStall), level)
	}
	cases := []struct {
		policy     resourceadmission.GuardPolicy
		metric     resourceadmission.Metric
		advisories int
	}{
		{resourceadmission.GuardPolicy{DisableCPU: true}, resourceadmission.MetricCgroupMemory, 1},
		{resourceadmission.GuardPolicy{DisableMemory: true}, resourceadmission.MetricCgroupCPU, 0},
	}
	for _, tc := range cases {
		checker, _, _ := newTestChecker(t, samplefixture.WithCgroup(samplefixture.HealthySnapshots(4), samples...))
		checker.policy = tc.policy
		got, err := checker.Check(t.Context(), resolvers.Steady())
		if err != nil || !reflect.DeepEqual(got.Pressures(), []resourceadmission.Pressure{{Metric: tc.metric, Basis: resourceadmission.BasisSustained}}) {
			t.Fatalf("policy=%+v findings=%v err=%v", tc.policy, got.Pressures(), err)
		}
		if len(got.Advisories()) != tc.advisories || len(got.Unavailable()) != 0 {
			t.Fatalf("policy=%+v advisories=%v unavailable=%v", tc.policy, got.Advisories(), got.Unavailable())
		}
	}
}

func TestGuardSelectionControlsCriticalMemoryPrecheck(t *testing.T) {
	for _, cpuOff := range []bool{false, true} {
		ticks := samplefixture.HealthySnapshots(4)
		ticks[0].Memory = samplefixture.AvailableMemory(samplefixture.GiB/2 - 1)
		checker, obs, clk := newTestChecker(t, ticks)
		checker.policy = resourceadmission.GuardPolicy{DisableCPU: cpuOff, DisableMemory: !cpuOff}
		got, err := checker.Check(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if cpuOff {
			if assessmentview.Pressures(got)[resourceadmission.MetricHostMemory] != resourceadmission.BasisCritical || len(clk.Sleeps()) != 0 {
				t.Fatalf("enabled critical memory did not refuse immediately: %v", got.Pressures())
			}
		} else if got.Status() != resourceadmission.StatusClear || obs.memoryCalls != 0 {
			t.Fatalf("disabled memory precheck ran: %s calls%d", got.Status(), obs.memoryCalls)
		}
	}
}
