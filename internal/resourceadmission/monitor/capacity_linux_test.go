//go:build linux

package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotacpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/resolvers"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

// cpuMaxLevel is a level whose quota comes from a raw cpu.max text, so the
// capacity is exactly what the production parser yields.
func cpuMaxLevel(t *testing.T, cpuMax string, cpusetCPUs int, usageUS uint64) measurement.Reading[measurement.LevelCPU] {
	t.Helper()
	cpus, hasQuota, err := cgroup.ParseCPUMax(cpuMax)
	if err != nil {
		t.Fatalf("parseCPUMax(%q): %v", cpuMax, err)
	}
	return measurement.Observed(measurement.LevelCPU{QuotaCPUs: cpus, HasQuota: hasQuota, CPUSetCPUs: cpusetCPUs, UsageUS: usageUS})
}

func TestLevelCPUOutcomeEffectiveCapacityChangeIsUnknown(t *testing.T) {
	cases := []struct {
		name               string
		prevMax, curMax    string
		prevSet, curSet    int
		usageUS            uint64
		wantState          verdict.State
		wantTargetChanged  bool
		describeOldVerdict string
	}{
		{
			name: "quota lowered at the interval end", prevMax: "200000 100000", curMax: "50000 100000",
			usageUS: samplefixture.CPUSecond, wantTargetChanged: true,
			describeOldVerdict: "half the old capacity was judged 200% of the new one",
		},
		{
			name: "quota raised at the interval end", prevMax: "50000 100000", curMax: "200000 100000",
			usageUS: samplefixture.CPUSecond / 2, wantTargetChanged: true,
			describeOldVerdict: "a saturated old quota was judged 25% of the new one",
		},
		{
			name: "cpuset becomes the tighter bound", prevMax: "max 100000", curMax: "max 100000", prevSet: 4, curSet: 1,
			usageUS: 2 * samplefixture.CPUSecond, wantTargetChanged: true,
			describeOldVerdict: "half of four CPUs was judged 200% of one",
		},
		{
			name: "period and quota change proportionally", prevMax: "33333 100000", curMax: "66666 200000",
			usageUS: 330_000, wantState: verdict.StateHot,
		},
		{
			name: "cpuset changes while the quota stays the bottleneck", prevMax: "50000 100000", curMax: "50000 100000", prevSet: 8, curSet: 2,
			usageUS: 500_000, wantState: verdict.StateHot,
		},
		{
			name: "unchanged capacity below threshold", prevMax: "50000 100000", curMax: "50000 100000",
			usageUS: 400_000, wantState: verdict.StateClear,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prev := cpuMaxLevel(t, tc.prevMax, tc.prevSet, samplefixture.CPUSecond)
			cur := cpuMaxLevel(t, tc.curMax, tc.curSet, samplefixture.CPUSecond+tc.usageUS)
			got := quotacpu.Level(prev, cur, time.Second)
			if tc.wantTargetChanged {
				if got != verdict.Unknown(resourceadmission.ReasonTargetChanged) {
					t.Fatalf("outcome = %+v, want target_changed (%s)", got, tc.describeOldVerdict)
				}
				return
			}
			if got.State != tc.wantState || got.Reason != "" {
				t.Fatalf("outcome = %+v, want state %d with no reason", got, tc.wantState)
			}
		})
	}
}

// quotaTicks builds one cgroup reading per tick from a quota in CPUs and
// cumulative usage.
func quotaTicks(quotas []float64, usage []uint64) []measurement.Snapshot {
	samples := make([]measurement.Reading[measurement.CgroupSample], len(quotas))
	for i := range samples {
		samples[i] = samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.QuotaLevel(quotas[i], usage[i]))
	}
	return samplefixture.WithCgroup(samplefixture.HealthySnapshots(len(quotas)), samples...)
}

func TestCheckCannotConfirmCPUPressureAcrossACapacityChange(t *testing.T) {
	// Two CPUs, then 0.5 from the first interval's end: the first interval
	// used half the old quota, and only the next two saturate the new one.
	lowered := quotaTicks([]float64{2, 0.5, 0.5, 0.5}, []uint64{0, samplefixture.CPUSecond, 3 * samplefixture.CPUSecond / 2, 2 * samplefixture.CPUSecond})
	checker, _, _ := newTestChecker(t, lowered)
	got, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status() == resourceadmission.StatusPressure {
		t.Fatalf("pressures = %v, want no confirmation from an interval measured against a changed quota", got.Pressures())
	}
	if assessmentview.Unavailable(got)[resourceadmission.MetricCgroupCPU] != resourceadmission.ReasonTargetChanged {
		t.Fatalf("unavailable = %v, want cgroup cpu target_changed", got.Unavailable())
	}

	stable := quotaTicks([]float64{0.5, 0.5, 0.5, 0.5}, []uint64{0, samplefixture.CPUSecond / 2, samplefixture.CPUSecond, 3 * samplefixture.CPUSecond / 2})
	checker, _, _ = newTestChecker(t, stable)
	got, err = checker.Check(context.Background(), resolvers.Steady())
	if err != nil || assessmentview.Pressures(got)[resourceadmission.MetricCgroupCPU] != resourceadmission.BasisSustained {
		t.Fatalf("pressures = %v err = %v, want a later check with three stable saturated intervals to refuse", got.Pressures(), err)
	}
}
