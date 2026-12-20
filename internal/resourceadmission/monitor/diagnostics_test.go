package monitor

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/assessmentview"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/diagnosticfixture"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
)

func TestCheckHostCPUDiagnosticsUseOnlyConsumedSamples(t *testing.T) {
	// Independent counter arithmetic: (105-10)/(140-40)=.95,
	// (303-105)/(340-140)=.99, (600-303)/(640-340)=.99.
	ticks := samplefixture.HealthySnapshots(4)
	for i, counters := range []measurement.CPUCounters{{Busy: 10, Total: 40}, {Busy: 105, Total: 140}, {Busy: 303, Total: 340}, {Busy: 600, Total: 640}} {
		ticks[i].CPU = measurement.Observed(counters)
	}
	checker, observer, clock := newTestChecker(t, ticks)
	assessment, err := checker.Check(context.Background(), nil)
	if err != nil || assessmentview.Pressures(assessment)[resourceadmission.MetricHostCPU] != resourceadmission.BasisSustained {
		t.Fatalf("pressure=%v err=%v", assessment.Pressures(), err)
	}
	wantUnit := resourceadmission.CPUCounterSeconds
	if runtime.GOOS == "linux" {
		wantUnit = resourceadmission.CPUCounterTicks
	}
	want := &resourceadmission.HostCPUDiagnostics{
		CounterUnit: wantUnit, BusyThreshold: 0.95, RequiredStreak: 3,
		Intervals: []resourceadmission.HostCPUInterval{
			{ElapsedMilliseconds: 1000, BusyDelta: diagnosticfixture.Number(95), TotalDelta: diagnosticfixture.Number(100), BusyFraction: diagnosticfixture.Number(0.95), Classification: resourceadmission.CPUIntervalHot, UnavailableReason: ""},
			{ElapsedMilliseconds: 1000, BusyDelta: diagnosticfixture.Number(198), TotalDelta: diagnosticfixture.Number(200), BusyFraction: diagnosticfixture.Number(0.99), Classification: resourceadmission.CPUIntervalHot, UnavailableReason: ""},
			{ElapsedMilliseconds: 1000, BusyDelta: diagnosticfixture.Number(297), TotalDelta: diagnosticfixture.Number(300), BusyFraction: diagnosticfixture.Number(0.99), Classification: resourceadmission.CPUIntervalHot, UnavailableReason: ""},
		},
	}
	if got := assessment.HostCPUDiagnostics(); !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostics=%+v, want %+v", got, want)
	}
	if len(observer.targets) != 4 || observer.memoryCalls != 1 || len(clock.Sleeps()) != 3 {
		t.Fatalf("unexpected extra observations: ticks=%d prechecks=%d waits=%d", len(observer.targets), observer.memoryCalls, len(clock.Sleeps()))
	}
}

func TestHostCPUDiagnosticsOmittedWithoutConfirmedCPUOrAfterCancellation(t *testing.T) {
	for name, findings := range map[string]resourceadmission.Findings{
		"clear":           {},
		"unknown":         {Unavailable: []resourceadmission.Unavailable{{Metric: resourceadmission.MetricHostCPU, Reason: resourceadmission.ReasonUnreadable}}},
		"memory pressure": {Pressures: []resourceadmission.Pressure{{Metric: resourceadmission.MetricHostMemory, Basis: resourceadmission.BasisCritical}}},
	} {
		findings.HostCPU = diagnosticfixture.HostCPU()
		if got := resourceadmission.NewAssessment(time.Time{}, resourceadmission.Scope{}, findings).HostCPUDiagnostics(); got != nil {
			t.Errorf("%s exposed CPU evidence: %+v", name, got)
		}
	}
	ticks := samplefixture.WithCPU(samplefixture.HealthySnapshots(4), samplefixture.CPUSeries(0.99, 0.99, 0.99))
	checker, observer, clock := newTestChecker(t, ticks)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock.OnSleep = cancel
	assessment, err := checker.Check(ctx, nil)
	if !errors.Is(err, context.Canceled) || assessment.HostCPUDiagnostics() != nil || len(observer.targets) != 1 {
		t.Fatalf("cancelled check retained evidence or sampled again: assessment=%+v err=%v ticks=%d", assessment, err, len(observer.targets))
	}
}
