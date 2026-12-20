package leaseprobe

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff/internal/leasefixture"
	"golang.org/x/sys/unix"
)

func TestContinuationFailureDistinguishesLeaseObservationFromBusy(t *testing.T) {
	// The canonical lease observer rejects a missing handle; it does not prove
	// contention and must never produce a busy diagnostic for that fault.
	err := RequireRunnerLeaseRelease(t.Context(), nil)
	if continuationfailure.ReasonOf(err) != "predecessor_runner_lease_observation_failed" || !errors.Is(err, task.ErrInvalidPermit) || errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("invalid lease observation became busy: %v (%q)", err, continuationfailure.ReasonOf(err))
	}
}

// A concurrent continuation briefly holds the predecessor run lock while it
// validates its session release proof. The released-lease probe must retry
// that contention instead of reporting the runner active (CI flake on
// TestGuardedContinuationLostResponseAndConcurrentReplayKeepOneSuccessor).
func TestRunnerLeaseReleaseRetriesTransientRunLockContention(t *testing.T) {
	store, td, _, _ := leasefixture.Terminal(t)
	fault := leasefixture.NewFault(leasefixture.Script{Failures: []error{unix.EWOULDBLOCK}})
	store.SetFaultInjector(fault)
	err := RequireRunnerLeaseRelease(t.Context(), td)
	store.SetFaultInjector(nil)
	if err != nil {
		t.Fatalf("one-shot run-lock contention refused a released lease: %v (%q)", err, continuationfailure.ReasonOf(err))
	}
	if fault.RunCalls() < 2 {
		t.Fatal("one-shot run-lock contention was not retried")
	}
}

func TestRunnerLeaseReleaseReportsPersistentContentionAsBusy(t *testing.T) {
	store, td, _, _ := leasefixture.Terminal(t)
	failures := make([]error, 1000)
	for index := range failures {
		failures[index] = unix.EWOULDBLOCK
	}
	store.SetFaultInjector(leasefixture.NewFault(leasefixture.Script{Failures: failures}))
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err := RequireRunnerLeaseRelease(ctx, td)
	store.SetFaultInjector(nil)
	if continuationfailure.ReasonOf(err) != continuationfailure.PredecessorRunnerLeaseBusy || !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("persistent run-lock ownership was not reported busy: %v (%q)", err, continuationfailure.ReasonOf(err))
	}
}
