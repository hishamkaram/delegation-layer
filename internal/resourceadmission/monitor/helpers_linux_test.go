//go:build linux

package monitor

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/tickclock"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func TestAccountedGrowthNeverPassesADecrease(t *testing.T) {
	const added = fixtureCacheBytes
	cases := []struct {
		name          string
		before, after uint64
		want          bool
	}{
		{"exact growth", 10 << 20, 10<<20 + added, true},
		{"growth within slack", 10 << 20, 10<<20 + added - accountingSlackBytes, true},
		{"growth short by more than slack", 10 << 20, 10<<20 + added - accountingSlackBytes - 1, false},
		{"no change", 10 << 20, 10 << 20, false},
		{"decrease", 10 << 20, 10<<20 - (4 << 10), false},
		{"one byte decrease", 10 << 20, 10<<20 - 1, false},
		{"decrease to zero", 10 << 20, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := accountedGrowth(tc.before, tc.after, added); got != tc.want {
				t.Fatalf("accountedGrowth(%d, %d, %d) = %t, want %t", tc.before, tc.after, added, got, tc.want)
			}
		})
	}
}

func TestTickRecorderStampsTheCheckersTimeAfterTheLoadHook(t *testing.T) {
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	clk := tickclock.New()
	var hookEnds []time.Time
	rec := &tickRecorder{
		observer: &fakeObserver{ticks: ticks, path: measurement.Observed(""), untargeted: true},
		base:     clk,
		after: func(int) {
			clk.Advance(sampleInterval / 2)
			hookEnds = append(hookEnds, clk.Now())
		},
	}
	got, err := newChecker(rec, rec, checkBudget).Check(context.Background(), nil)
	if err != nil || assessmentview.Pressures(got)[resourceadmission.MetricHostCPU] != resourceadmission.BasisSustained {
		t.Fatalf("pressures = %v err = %v, want the scripted sustained CPU", got.Pressures(), err)
	}
	if len(rec.snaps) != 4 || !reflect.DeepEqual(rec.stamps, hookEnds) {
		t.Fatalf("snaps %d stamps %v, want one stamp per tick taken after its hook %v", len(rec.snaps), rec.stamps, hookEnds)
	}
	for i, d := range rec.intervals() {
		if want := hookEnds[i+1].Sub(hookEnds[i]); d != want {
			t.Fatalf("interval %d = %v, want the checker's %v", i, d, want)
		}
	}
}

func TestHotStreakCountsOnlyConsecutiveSaturatedIntervals(t *testing.T) {
	hot, clear, unknown := verdict.Hot(), verdict.Clear(), verdict.Unknown(resourceadmission.ReasonDeadline)
	cases := []struct {
		name     string
		outcomes []verdict.Outcome
		want     int
	}{
		{"none", nil, 0},
		{"three in a row", []verdict.Outcome{hot, hot, hot}, 3},
		{"three in total split by clear", []verdict.Outcome{hot, hot, clear, hot}, 2},
		{"three in total split by unknown", []verdict.Outcome{hot, unknown, hot, hot}, 2},
		{"longest run wins", []verdict.Outcome{hot, clear, hot, hot, hot}, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hotStreak(tc.outcomes); got != tc.want {
				t.Fatalf("hotStreak = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCPUInvalidationIsOnlyTheCanonicalWithdrawals(t *testing.T) {
	at := time.Unix(1_000, 0)
	for reason, want := range map[resourceadmission.Reason]bool{
		resourceadmission.ReasonDeadline: true, resourceadmission.ReasonTargetChanged: true, resourceadmission.ReasonTargetUnavailable: true,
		resourceadmission.ReasonUnreadable: false, resourceadmission.ReasonPressureUnavailable: false,
	} {
		got := resourceadmission.NewAssessment(at, resourceadmission.Scope{}, resourceadmission.Findings{Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricCgroupCPU, Reason: reason}}})
		if cpuInvalidated(got) != want {
			t.Fatalf("cgroup CPU %s: invalidated %t, want %t", reason, !want, want)
		}
	}
	other := resourceadmission.NewAssessment(at, resourceadmission.Scope{}, resourceadmission.Findings{Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricCgroupMemory, Reason: resourceadmission.ReasonDeadline}}})
	if cpuInvalidated(other) {
		t.Fatal("a cgroup memory deadline must not withdraw cgroup CPU")
	}
}

func TestCPUIntervalLogNamesUnavailableReadingsWithoutPanicking(t *testing.T) {
	level := func(usage uint64) measurement.CgroupLevel { return samplefixture.QuotaLevel(containerQuotaCPUs, usage) }
	cases := map[string][2]measurement.Reading[measurement.CgroupSample]{
		"expired reading":   {samplefixture.CgroupAt(measurement.Observed(uint64(0)), level(0)), measurement.Unobserved[measurement.CgroupSample](resourceadmission.ReasonDeadline)},
		"no level":          {measurement.Observed(measurement.CgroupSample{Path: samplefixture.Path}), measurement.Observed(measurement.CgroupSample{Path: samplefixture.Path})},
		"cpu unreadable":    {samplefixture.CgroupAt(measurement.Observed(uint64(0)), measurement.CgroupLevel{CPU: measurement.Unobserved[measurement.LevelCPU](resourceadmission.ReasonUnreadable)}), samplefixture.CgroupAt(measurement.Observed(uint64(0)), level(1))},
		"counter backwards": {samplefixture.CgroupAt(measurement.Observed(uint64(0)), level(2*samplefixture.CPUSecond)), samplefixture.CgroupAt(measurement.Observed(uint64(0)), level(samplefixture.CPUSecond))},
	}
	for name, pair := range cases {
		t.Run(name, func(t *testing.T) {
			if used, missing := cgroupCPUUsage(pair[0], pair[1]); missing == "" {
				t.Fatalf("usage %d, want the reading named unavailable", used)
			}
			at := time.Unix(1_000, 0)
			rec := &tickRecorder{
				snaps:  []measurement.Snapshot{{Cgroup: pair[0]}, {Cgroup: pair[1]}},
				stamps: []time.Time{at, at.Add(sampleInterval)},
			}
			logCPUIntervals(t, 1, rec)
		})
	}
	used, missing := cgroupCPUUsage(samplefixture.CgroupAt(measurement.Observed(uint64(0)), level(samplefixture.CPUSecond)), samplefixture.CgroupAt(measurement.Observed(uint64(0)), level(samplefixture.CPUSecond+500_000)))
	if missing != "" || used != 500_000 {
		t.Fatalf("usage %d missing %q, want 500000us", used, missing)
	}
}
