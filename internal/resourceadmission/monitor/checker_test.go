package monitor

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/resolvers"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/tickclock"
)

var oneSecond = []time.Duration{time.Second, time.Second, time.Second}

func TestCheckHealthyFirstPositiveIntervalFinishesAfterOneSecond(t *testing.T) {
	checker, obs, clk := newTestChecker(t, samplefixture.HealthySnapshots(4))
	got, err := checker.Check(context.Background(), nil)
	if err != nil {
		t.Fatalf("Check error = %v", err)
	}
	if got.Status() != resourceadmission.StatusClear || len(got.Unavailable()) != 0 {
		t.Fatalf("status = %s unavailable = %v, want clear", got.Status(), got.Unavailable())
	}
	if !reflect.DeepEqual(clk.Sleeps(), oneSecond[:1]) || len(obs.targets) != 2 {
		t.Fatalf("sleeps = %v observations = %d, want one wait and a baseline plus one interval", clk.Sleeps(), len(obs.targets))
	}
}

func TestCheckBaselineWarningIsNotCountedTowardTheThreeIntervals(t *testing.T) {
	low, ok := samplefixture.AvailableMemory(samplefixture.GiB-1), samplefixture.AvailableMemory(2*samplefixture.GiB)
	cases := []struct {
		name    string
		samples [4]measurement.Reading[measurement.HostMemory]
		want    resourceadmission.Status
		sleeps  int
	}{
		{"low baseline then healthy interval", [4]measurement.Reading[measurement.HostMemory]{low, ok, ok, ok}, resourceadmission.StatusClear, 1},
		{"low baseline plus two low intervals", [4]measurement.Reading[measurement.HostMemory]{low, low, low, ok}, resourceadmission.StatusClear, 3},
		{"low baseline plus three low intervals", [4]measurement.Reading[measurement.HostMemory]{low, low, low, low}, resourceadmission.StatusPressure, 3},
		{"healthy baseline plus three low intervals", [4]measurement.Reading[measurement.HostMemory]{ok, low, low, low}, resourceadmission.StatusPressure, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks := samplefixture.HealthySnapshots(4)
			for i := range ticks {
				ticks[i].Memory = tc.samples[i]
			}
			checker, _, clk := newTestChecker(t, ticks)
			got, err := checker.Check(context.Background(), nil)
			if err != nil || got.Status() != tc.want || len(clk.Sleeps()) != tc.sleeps {
				t.Fatalf("status = %s err = %v sleeps = %d, want %s with %d", got.Status(), err, len(clk.Sleeps()), tc.want, tc.sleeps)
			}
		})
	}
}

func TestCheckUnreadableMetricDoesNotHoldTheCheckOpenButStaysReported(t *testing.T) {
	ticks := samplefixture.HealthySnapshots(4)
	for i := range ticks {
		ticks[i].Memory = measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable)
	}
	checker, _, clk := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil || got.Status() != resourceadmission.StatusUnknown || len(clk.Sleeps()) != 1 {
		t.Fatalf("status = %s err = %v sleeps = %d, want unknown after one interval", got.Status(), err, len(clk.Sleeps()))
	}
	if assessmentview.Unavailable(got)[resourceadmission.MetricHostMemory] != resourceadmission.ReasonUnreadable {
		t.Fatalf("unavailable = %v", got.Unavailable())
	}
}

func TestCheckHotCPUKeepsSamplingPastAnUnreadableMetric(t *testing.T) {
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	for i := range ticks {
		ticks[i].Memory = measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable)
	}
	checker, _, clk := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil || assessmentview.Pressures(got)[resourceadmission.MetricHostCPU] != resourceadmission.BasisSustained || len(clk.Sleeps()) != 3 {
		t.Fatalf("pressures = %v err = %v sleeps = %d, want sustained cpu after three intervals", got.Pressures(), err, len(clk.Sleeps()))
	}
}

func TestCheckSustainedCPUNeedsThreeConsecutiveBusyIntervals(t *testing.T) {
	cases := []struct {
		name   string
		shares []float64
		want   resourceadmission.Status
		sleeps int
	}{
		{"three busy", []float64{0.96, 0.99, 0.95}, resourceadmission.StatusPressure, 3},
		{"spike then clear", []float64{0.99, 0.99, 0.10}, resourceadmission.StatusClear, 3},
		{"cleared after the first busy interval", []float64{0.99, 0.10, 0.99}, resourceadmission.StatusClear, 2},
		{"just under threshold", []float64{0.949, 0.949, 0.949}, resourceadmission.StatusClear, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(tc.shares...))
			checker, _, clk := newTestChecker(t, ticks)
			got, err := checker.Check(context.Background(), nil)
			if err != nil || got.Status() != tc.want || len(clk.Sleeps()) != tc.sleeps {
				t.Fatalf("status = %s err = %v sleeps = %d, want %s with %d", got.Status(), err, len(clk.Sleeps()), tc.want, tc.sleeps)
			}
			if tc.want == resourceadmission.StatusPressure && assessmentview.Pressures(got)[resourceadmission.MetricHostCPU] != resourceadmission.BasisSustained {
				t.Fatalf("pressures = %v, want sustained host cpu", got.Pressures())
			}
			if (got.HostCPUDiagnostics() != nil) != (tc.want == resourceadmission.StatusPressure) {
				t.Fatalf("diagnostics must accompany only confirmed CPU pressure: %+v", got.HostCPUDiagnostics())
			}
		})
	}
}

func TestCheckStopsAtFirstConfirmedPressure(t *testing.T) {
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	checker, obs, clk := newTestChecker(t, ticks)
	if _, err := checker.Check(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(obs.targets) != 4 || len(clk.Sleeps()) != 3 {
		t.Fatalf("observations = %d sleeps = %d, want 4 and 3", len(obs.targets), len(clk.Sleeps()))
	}
}

func TestCheckCriticalHostMemoryRefusesBeforeAnyWait(t *testing.T) {
	cases := []struct {
		name   string
		memory measurement.Reading[measurement.HostMemory]
	}{
		{"linux below half reserve", samplefixture.AvailableMemory(samplefixture.GiB/2 - 1)},
		{"darwin critical flag", samplefixture.VMMemory(measurement.VMPressureCritical)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks := samplefixture.HealthySnapshots(4)
			ticks[0].Memory = tc.memory
			checker, obs, clk := newTestChecker(t, ticks)
			got, err := checker.Check(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if assessmentview.Pressures(got)[resourceadmission.MetricHostMemory] != resourceadmission.BasisCritical {
				t.Fatalf("pressures = %v, want critical host memory", got.Pressures())
			}
			if len(clk.Sleeps()) != 0 || len(obs.targets) != 0 {
				t.Fatalf("sleeps = %v observations = %d, want the precheck to decide alone", clk.Sleeps(), len(obs.targets))
			}
		})
	}
}

func TestCheckSustainedLowMemoryNeedsThreeConsecutiveIntervals(t *testing.T) {
	low, ok := samplefixture.AvailableMemory(samplefixture.GiB-1), samplefixture.AvailableMemory(2*samplefixture.GiB)
	warn, normal := samplefixture.VMMemory(measurement.VMPressureWarning), samplefixture.VMMemory(measurement.VMPressureNormal)
	cases := []struct {
		name    string
		samples [4]measurement.Reading[measurement.HostMemory]
		want    resourceadmission.Status
		sleeps  int
	}{
		{"three low intervals", [4]measurement.Reading[measurement.HostMemory]{ok, low, low, low}, resourceadmission.StatusPressure, 3},
		{"two low then recovered", [4]measurement.Reading[measurement.HostMemory]{ok, low, low, ok}, resourceadmission.StatusClear, 3},
		{"warning flag three intervals", [4]measurement.Reading[measurement.HostMemory]{normal, warn, warn, warn}, resourceadmission.StatusPressure, 3},
		{"warning flag twice", [4]measurement.Reading[measurement.HostMemory]{normal, warn, warn, normal}, resourceadmission.StatusClear, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ticks := samplefixture.HealthySnapshots(4)
			for i := range ticks {
				ticks[i].Memory = tc.samples[i]
			}
			checker, _, clk := newTestChecker(t, ticks)
			got, err := checker.Check(context.Background(), nil)
			if err != nil || got.Status() != tc.want || len(clk.Sleeps()) != tc.sleeps {
				t.Fatalf("status = %s err = %v sleeps = %d, want %s with %d", got.Status(), err, len(clk.Sleeps()), tc.want, tc.sleeps)
			}
		})
	}
}

func TestCheckUnknownSampleBreaksOnlyItsOwnMetric(t *testing.T) {
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	ticks[2].CPU = measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable)
	checker, _, _ := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s, want unknown: a missing reading must not count as busy or idle", got.Status())
	}
	want := map[resourceadmission.Metric]resourceadmission.Reason{resourceadmission.MetricHostCPU: resourceadmission.ReasonUnreadable}
	if !reflect.DeepEqual(assessmentview.Unavailable(got), want) {
		t.Fatalf("unavailable = %v, want only host cpu", got.Unavailable())
	}
}

func TestCheckCounterResetIsUnknownNotZero(t *testing.T) {
	cpus := samplefixture.CPUSeries(0.99, 0.99, 0.99)
	cpus[2] = measurement.Observed(measurement.CPUCounters{Busy: 1, Total: 2})
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), cpus)
	checker, _, _ := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil || got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s err = %v, want unknown", got.Status(), err)
	}
	if assessmentview.Unavailable(got)[resourceadmission.MetricHostCPU] != resourceadmission.ReasonCounterReset {
		t.Fatalf("unavailable = %v, want counter_reset", got.Unavailable())
	}
	if got.HostCPUDiagnostics() != nil {
		t.Fatal("a counter reset must not expose confirmed CPU evidence")
	}
}

func TestCheckConfirmedPressureWinsOverAnotherMissingMetric(t *testing.T) {
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	for i := range ticks {
		ticks[i].Memory = measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnreadable)
	}
	checker, _, _ := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status() != resourceadmission.StatusPressure {
		t.Fatalf("status = %s, want pressure", got.Status())
	}
	if assessmentview.Unavailable(got)[resourceadmission.MetricHostMemory] != resourceadmission.ReasonUnreadable {
		t.Fatalf("unavailable = %v, want the missing memory still reported", got.Unavailable())
	}
}

func TestCheckMissingMetricAloneIsUnknownNotHealthy(t *testing.T) {
	ticks := samplefixture.HealthySnapshots(4)
	for i := range ticks {
		ticks[i].Memory = measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnsupportedPlatform)
	}
	checker, _, _ := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil || got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s err = %v, want unknown", got.Status(), err)
	}
}

func TestCheckNilResolverLeavesCgroupMetricsUnknown(t *testing.T) {
	ticks := samplefixture.HealthySnapshots(4)
	for i := range ticks {
		ticks[i].Cgroup = measurement.Unobserved[measurement.CgroupSample](resourceadmission.ReasonTargetUnavailable)
	}
	checker, obs, _ := newTestChecker(t, ticks)
	got, err := checker.Check(context.Background(), nil)
	if err != nil || got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s err = %v, want unknown", got.Status(), err)
	}
	want := map[resourceadmission.Metric]resourceadmission.Reason{resourceadmission.MetricCgroupCPU: resourceadmission.ReasonTargetUnavailable, resourceadmission.MetricCgroupMemory: resourceadmission.ReasonTargetUnavailable}
	if !reflect.DeepEqual(assessmentview.Unavailable(got), want) {
		t.Fatalf("unavailable = %v, want both cgroup metrics", got.Unavailable())
	}
	for _, target := range obs.targets {
		if target != nil {
			t.Fatalf("observer received target %v, want nil", *target)
		}
	}
}

func TestCheckResolverFailureAndInvalidTargetAreUnavailable(t *testing.T) {
	cases := map[string]resolvers.Func{
		"error": func(context.Context) (resourceadmission.Target, error) {
			return resolvers.Target(), resolvers.ErrResolver
		},
		"empty": func(context.Context) (resourceadmission.Target, error) { return resourceadmission.Target{}, nil },
		"no pid or cgroup": func(context.Context) (resourceadmission.Target, error) {
			return resourceadmission.Target{Identity: "x"}, nil
		},
	}
	for name, resolver := range cases {
		t.Run(name, func(t *testing.T) {
			checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(4))
			if _, err := checker.Check(context.Background(), resolver); err != nil {
				t.Fatalf("resolver failure must not fail the check: %v", err)
			}
			if obs.targets[0] != nil {
				t.Fatalf("observer received %v, want nil target", *obs.targets[0])
			}
		})
	}
}

func TestCheckPassesResolvedTargetAndCallsResolverBeforeAndAfter(t *testing.T) {
	checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(4))
	resolver := resolvers.Steady()
	got, err := checker.Check(context.Background(), resolver)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.Calls() != 2 {
		t.Fatalf("resolver calls = %d, want before and after", resolver.Calls())
	}
	if obs.targets[0] == nil || *obs.targets[0] != resolvers.Target() {
		t.Fatalf("observer target = %v, want %v", obs.targets[0], resolvers.Target())
	}
	if got.Scope().TargetIdentity != resolvers.Target().Identity {
		t.Fatalf("scope = %+v, want the target identity", got.Scope())
	}
}

func TestCheckCancellationKeepsCallerSemantics(t *testing.T) {
	t.Run("already cancelled", func(t *testing.T) {
		checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(4))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := checker.Check(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(obs.targets) != 0 {
			t.Fatal("a cancelled check must not sample")
		}
	})
	t.Run("cancelled while waiting", func(t *testing.T) {
		checker, _, clk := newTestChecker(t, samplefixture.HealthySnapshots(4))
		ctx, cancel := context.WithCancel(context.Background())
		clk.Block = true
		clk.OnSleep = cancel
		if _, err := checker.Check(ctx, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
	t.Run("caller deadline", func(t *testing.T) {
		checker, _, clk := newTestChecker(t, samplefixture.HealthySnapshots(4))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		clk.Block = true
		if _, err := checker.Check(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want the caller's deadline error", err)
		}
	})
	t.Run("cancelled in resolver", func(t *testing.T) {
		checker, _, _ := newTestChecker(t, samplefixture.HealthySnapshots(4))
		ctx, cancel := context.WithCancel(context.Background())
		resolver := resolvers.Func(func(context.Context) (resourceadmission.Target, error) {
			cancel()
			return resourceadmission.Target{}, context.Canceled
		})
		if _, err := checker.Check(ctx, resolver); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})
}

func TestCheckOwnBudgetExpiryIsUnknownWithoutError(t *testing.T) {
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	obs := &fakeObserver{ticks: ticks, path: measurement.Observed("")}
	clk := tickclock.New()
	clk.Block = true
	checker := newChecker(obs, clk, 20*time.Millisecond)
	got, err := checker.Check(context.Background(), nil)
	if err != nil {
		t.Fatalf("own budget expiry must not be an error: %v", err)
	}
	if got.Status() != resourceadmission.StatusUnknown {
		t.Fatalf("status = %s, want unknown", got.Status())
	}
	want := map[resourceadmission.Metric]resourceadmission.Reason{resourceadmission.MetricHostCPU: resourceadmission.ReasonDeadline, resourceadmission.MetricHostMemory: resourceadmission.ReasonDeadline}
	if !reflect.DeepEqual(assessmentview.Unavailable(got), want) {
		t.Fatalf("unavailable = %v, want every unfinished metric with deadline", got.Unavailable())
	}
}
