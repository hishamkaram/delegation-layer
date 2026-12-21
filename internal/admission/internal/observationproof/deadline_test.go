package observationproof

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/prooffixture"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
)

// The final bounded read after a canceled observation keeps a failed proof
// that ended beside its own deadline, instead of reporting no recorded facts
// and no error; the retry proves and returns the eligible facts.
func TestFinalObservationReadKeepsAFailedProofBesideTheDeadline(t *testing.T) {
	store, operation := prooffixture.Completed(t)
	// Keep the real journal and the production watchdog. Only the injected
	// lock delay should spend the read budget, regardless of host fsync time.
	synctest.Test(t, func(t *testing.T) {
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		const delay = supervisortimeout.InspectionStatusWatchdog + 200*time.Millisecond
		store.SetFaultInjector(&prooffixture.DeadlineFault{At: prooffixture.LifetimeLaunchReadLock, Wait: delay})
		t.Cleanup(func() { store.SetFaultInjector(nil) })
		facts, _, terminal, err := AfterObservation(canceled, operation, nil)
		prooffixture.RequireDeadlineBesideFailedProof(t, "final observation read", facts, err)
		if terminal {
			t.Fatal("final observation read reported terminal facts beside its failed proof")
		}
		store.SetFaultInjector(nil)
		facts, _, terminal, err = AfterObservation(canceled, operation, nil)
		if err != nil || !terminal || string(facts) != "{\"eligible\":true}\n" {
			t.Fatalf("final observation read retry = %s, %t, %v; want the proven eligible facts", facts, terminal, err)
		}
		control := &prooffixture.DeadlineFault{At: prooffixture.LifetimeLaunchReadLock, Wait: delay, AllowProof: true}
		store.SetFaultInjector(control)
		facts, _, terminal, err = AfterObservation(canceled, operation, nil)
		if !control.Expired.Load() || facts != nil || terminal || err != nil {
			t.Fatalf("deadline alone = %s, %t, %v; want an inconclusive read", facts, terminal, err)
		}
	})
}

func TestFinalObservationDeadlineKeepsUnlockFault(t *testing.T) {
	for _, direct := range []bool{true, false} {
		name := "final"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			store, operation := prooffixture.Completed(t)
			prooffixture.FailDeadlineUnlock(t, store, operation, prooffixture.LifetimeLaunchReadLock, supervisortimeout.InspectionStatusWatchdog+200*time.Millisecond)
			synctest.Test(t, func(t *testing.T) {
				if direct {
					ctx, cancel := context.WithTimeout(t.Context(), supervisortimeout.InspectionStatusWatchdog)
					defer cancel()
					facts, _, _, err := inspectionproof.RecordedInspectionFacts(ctx, operation)
					prooffixture.RequireDeadlineAndUnlockFault(t, facts, err)
					return
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				facts, _, terminal, err := AfterObservation(ctx, operation, nil)
				prooffixture.RequireDeadlineAndUnlockFault(t, facts, err)
				if terminal {
					t.Fatal("final observation returned a terminal decision on failed unlock")
				}
			})
		})
	}
}
