//go:build linux

package monitor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/cpuload"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	guardlimits "github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/limits"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/quotacpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

// A cgroup quota is a cap, not a guarantee: on a busy host the container may
// receive less than 0.5 CPU and never saturate. Each scenario therefore makes
// a bounded number of attempts. Every attempt checks the verdict against its
// own real intervals in both directions, and a mismatch fails at once. When no
// attempt produced the scenario's precondition, the test fails with
// fixtureUnavailableMarker: the fixture was not demonstrated, which is not a
// verdict mismatch and not native proof.
const cpuAttempts = 5

// fixtureUnavailableMarker names a failed native test whose fixture never
// produced its precondition, so a log reader can tell it from a wrong verdict.
const fixtureUnavailableMarker = "NATIVE_FIXTURE_PRECONDITION_UNAVAILABLE"

func fixtureUnavailable(t *testing.T, fixture string, attempts int, want string) {
	t.Helper()
	t.Fatalf("%s fixture=%s attempts=%d: the host never delivered %s; every attempt's verdict matched its intervals",
		fixtureUnavailableMarker, fixture, attempts, want)
}

// cgroupCPUIntervals classifies each recorded interval with the production
// rule over the real cgroup usage counters and the elapsed time the checker
// itself measured.
func cgroupCPUIntervals(rec *tickRecorder) []verdict.Outcome {
	var out []verdict.Outcome
	for i, elapsed := range rec.intervals() {
		out = append(out, quotacpu.Group(rec.snaps[i].Cgroup, rec.snaps[i+1].Cgroup, elapsed))
	}
	return out
}

// hotStreak is the longest run of consecutive saturated intervals. A clear or
// unknown interval ends a run, as it ends the checker's streak.
func hotStreak(outcomes []verdict.Outcome) int {
	longest, run := 0, 0
	for _, o := range outcomes {
		if o.State != verdict.StateHot {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}

// cpuInvalidated reports whether the checker withdrew cgroup CPU after
// sampling: its own deadline or a target revalidation. Such an attempt can
// neither confirm nor refute a streak.
func cpuInvalidated(got resourceadmission.Assessment) bool {
	for _, reason := range []resourceadmission.Reason{resourceadmission.ReasonDeadline, resourceadmission.ReasonTargetChanged, resourceadmission.ReasonTargetUnavailable} {
		if containsUnavailable(got.Unavailable(), resourceadmission.Unavailable{Metric: resourceadmission.MetricCgroupCPU, Reason: reason}) {
			return true
		}
	}
	return false
}

// requireCPUVerdict checks one attempt in both directions: a cgroup CPU
// refusal needs requiredStreak consecutive saturated intervals, and such a
// streak must be refused unless the checker invalidated the metric. It
// returns whether the attempt was a qualified refusal.
func requireCPUVerdict(t *testing.T, attempt int, got resourceadmission.Assessment, outcomes []verdict.Outcome) bool {
	t.Helper()
	streak := hotStreak(outcomes)
	refused := containsPressure(got.Pressures(), resourceadmission.Pressure{Metric: resourceadmission.MetricCgroupCPU, Basis: resourceadmission.BasisSustained})
	switch {
	case containsPressure(got.Pressures(), resourceadmission.Pressure{Metric: resourceadmission.MetricCgroupCPU, Basis: resourceadmission.BasisCritical}):
		t.Fatalf("attempt %d: verdict mismatch: cgroup CPU has no critical rule but pressures %v", attempt, got.Pressures())
	case refused && streak < guardlimits.RequiredStreak:
		t.Fatalf("attempt %d: verdict mismatch: refused with a longest streak of %d saturated intervals %v",
			attempt, streak, outcomes)
	case !refused && streak >= guardlimits.RequiredStreak && !cpuInvalidated(got):
		t.Fatalf("attempt %d: verdict mismatch: %d saturated intervals in a row but pressures %v unavailable %v",
			attempt, streak, got.Pressures(), got.Unavailable())
	case refused && got.Status() != resourceadmission.StatusPressure:
		t.Fatalf("attempt %d: refusal with status %s", attempt, got.Status())
	}
	return refused
}

// cgroupCPUUsage is the target level's cgroup CPU usage over one interval, or
// why it cannot be computed.
func cgroupCPUUsage(prev, cur measurement.Reading[measurement.CgroupSample]) (uint64, string) {
	switch {
	case !prev.OK || !cur.OK:
		return 0, fmt.Sprintf("cgroup reading unavailable (%s, %s)", prev.Failure(), cur.Failure())
	case len(prev.Value.Levels) == 0 || len(cur.Value.Levels) == 0:
		return 0, "no cgroup level"
	}
	before, after := prev.Value.Levels[0].CPU, cur.Value.Levels[0].CPU
	switch {
	case !before.OK || !after.OK:
		return 0, fmt.Sprintf("cpu usage unavailable (%s, %s)", before.Failure(), after.Failure())
	case after.Value.UsageUS < before.Value.UsageUS:
		return 0, "cpu usage counter went backwards"
	}
	return after.Value.UsageUS - before.Value.UsageUS, ""
}

func logCPUIntervals(t *testing.T, attempt int, rec *tickRecorder) {
	t.Helper()
	outcomes := cgroupCPUIntervals(rec)
	for i, elapsed := range rec.intervals() {
		used, missing := cgroupCPUUsage(rec.snaps[i].Cgroup, rec.snaps[i+1].Cgroup)
		if missing != "" {
			t.Logf("attempt %d interval %d: %v elapsed, %s, outcome %+v", attempt, i, elapsed, missing, outcomes[i])
			continue
		}
		t.Logf("attempt %d interval %d: %v elapsed, cgroup usage %dus = %.3f of the 0.5 CPU quota, outcome %+v",
			attempt, i, elapsed, used, float64(used)/(float64(elapsed.Microseconds())*containerQuotaCPUs), outcomes[i])
	}
}

// checkUnderLoad runs one native Check whose load is scheduled by after.
func checkUnderLoad(t *testing.T, load *cpuload.Load, after func(tick int)) (resourceadmission.Assessment, *tickRecorder) {
	t.Helper()
	rec := &tickRecorder{observer: newNativeObserver(), after: after}
	ctx, cancel := context.WithTimeout(context.Background(), containerCheckWindow)
	defer cancel()
	started := time.Now()
	got, err := newChecker(rec, rec, checkBudget).Check(ctx, selfResolver{})
	elapsed := time.Since(started)
	load.Join()
	if err != nil {
		t.Fatalf("Check error = %v", err)
	}
	if elapsed > checkBudget+time.Second {
		t.Fatalf("Check took %v, want it bounded by %v", elapsed, checkBudget)
	}
	return got, rec
}

func TestNativeContainerFiniteQuotaCPUSpikeIsObservedThenClears(t *testing.T) {
	requireOwnedContainer(t)
	containerSample(t)
	for attempt := 1; attempt <= cpuAttempts; attempt++ {
		load := cpuload.New()
		t.Cleanup(load.Join)
		got, rec := checkUnderLoad(t, load, func(tick int) {
			switch tick {
			case 0:
				load.Start()
			case 1:
				load.Join()
			}
		})
		logCPUIntervals(t, attempt, rec)
		outcomes := cgroupCPUIntervals(rec)
		requireCPUVerdict(t, attempt, got, outcomes)
		if containsMetric(got.Pressures(), resourceadmission.MetricCgroupCPU) {
			t.Fatalf("attempt %d: a finite spike of one interval was refused: %v", attempt, got.Pressures())
		}
		if len(outcomes) >= 2 && outcomes[0].State == verdict.StateHot && outcomes[1].State == verdict.StateClear {
			return
		}
	}
	fixtureUnavailable(t, "cgroup_cpu_spike", cpuAttempts, "a saturated interval followed by a cleared one")
}

func TestNativeContainerSustainedQuotaCPUSaturationIsRefused(t *testing.T) {
	requireOwnedContainer(t)
	containerSample(t)
	for attempt := 1; attempt <= cpuAttempts; attempt++ {
		load := cpuload.New()
		t.Cleanup(load.Join)
		load.Start()
		got, rec := checkUnderLoad(t, load, nil)
		logCPUIntervals(t, attempt, rec)
		if requireCPUVerdict(t, attempt, got, cgroupCPUIntervals(rec)) {
			return
		}
	}
	fixtureUnavailable(t, "cgroup_cpu_sustained", cpuAttempts, fmt.Sprintf("%d saturated intervals in a row", guardlimits.RequiredStreak))
}

func containsMetric(all []resourceadmission.Pressure, metric resourceadmission.Metric) bool {
	for _, p := range all {
		if p.Metric == metric {
			return true
		}
	}
	return false
}

func containsPressure(all []resourceadmission.Pressure, want resourceadmission.Pressure) bool {
	for _, p := range all {
		if p == want {
			return true
		}
	}
	return false
}
