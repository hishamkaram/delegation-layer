package monitor

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/resolvers"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
)

func TestCheckerScope(t *testing.T) {
	t.Run("resolved target and membership", func(t *testing.T) {
		checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(1))
		obs.path = measurement.Observed("/system.slice/job.scope")
		got, err := checker.Scope(context.Background(), resolvers.Steady())
		want := resourceadmission.Scope{TargetIdentity: resolvers.Target().Identity, Cgroup: "/system.slice/job.scope"}
		if err != nil || got != want {
			t.Fatalf("scope = %+v err = %v, want %+v", got, err, want)
		}
	})
	t.Run("unreadable membership keeps identity", func(t *testing.T) {
		checker, obs, _ := newTestChecker(t, samplefixture.HealthySnapshots(1))
		obs.path = measurement.Unobserved[string](resourceadmission.ReasonScopeUnresolved)
		got, err := checker.Scope(context.Background(), resolvers.Steady())
		if err != nil || got != (resourceadmission.Scope{TargetIdentity: resolvers.Target().Identity}) {
			t.Fatalf("scope = %+v err = %v", got, err)
		}
	})
	t.Run("no resolver", func(t *testing.T) {
		checker, _, _ := newTestChecker(t, samplefixture.HealthySnapshots(1))
		got, err := checker.Scope(context.Background(), nil)
		if err != nil || got != (resourceadmission.Scope{}) {
			t.Fatalf("scope = %+v err = %v, want zero", got, err)
		}
	})
	t.Run("caller cancellation", func(t *testing.T) {
		checker, _, _ := newTestChecker(t, samplefixture.HealthySnapshots(1))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := checker.Scope(ctx, resolvers.Steady()); err == nil {
			t.Fatal("want the caller's context error")
		}
	})
}

func TestAssessmentScopeMatchesScopeForTheSameTarget(t *testing.T) {
	ticks := samplefixture.HealthySnapshots(4)
	for i := range ticks {
		ticks[i].Cgroup = samplefixture.CgroupAt(measurement.Observed(uint64(0)), samplefixture.MemoryLevel(64*samplefixture.GiB, samplefixture.GiB))
	}
	checker, obs, _ := newTestChecker(t, ticks)
	obs.path = measurement.Observed(samplefixture.Path)
	assessment, err := checker.Check(context.Background(), resolvers.Steady())
	if err != nil {
		t.Fatal(err)
	}
	scope, err := checker.Scope(context.Background(), resolvers.Steady())
	if err != nil {
		t.Fatal(err)
	}
	if !assessment.Reusable(assessment.ObservedAt(), scope) {
		t.Fatalf("assessment scope %+v does not cover %+v", assessment.Scope(), scope)
	}
}
