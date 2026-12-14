package task

import (
	"errors"
	"testing"
)

// unboundWaitEvidence builds a registered lifetime whose started worker Wait
// carries no bound worker identity: the guardian observed the exact child
// Wait, but the worker's process identity was never persisted.
func unboundWaitEvidence(t *testing.T, assurance string, withLaunch bool, cause string) LifetimeEvidence {
	t.Helper()
	intent := completionIntent("boot-current")
	if assurance == LifetimeAssuranceCooperative {
		intent.ScopeKind = LifetimeScopeProcessGroup
		intent.Assurance = LifetimeAssuranceCooperative
	}
	registration := completionRegistration(intent)
	launches := make([]LifetimeLaunchRecord, 0)
	if withLaunch {
		launches = completionLaunches(registration)
	}
	termination := completionTermination(registration, launches, cause)
	wait := LifetimeWorkerWaitRecord{
		SchemaVersion:      SchemaVersion,
		RootID:             completionRootID,
		TaskID:             completionTaskID,
		RegistrationSHA256: completionRegistrationHash(registration),
		ChildPID:           321,
		Result:             LifetimeWorkerWaitExitError,
		ExitCode:           completionExit(1),
		ObservedAt:         "2026-10-11T11:05:00Z",
	}
	return LifetimeEvidence{
		Intent:       &intent,
		Registration: &registration,
		Launches:     launches,
		Termination:  &termination,
		WorkerWait:   &wait,
	}
}

func TestLifetimeUnboundWorkerWaitClosesScopesWithoutLaunches(t *testing.T) {
	for _, tc := range []struct {
		name      string
		assurance string
		cause     string
	}{
		{name: "cooperative recovery", assurance: LifetimeAssuranceCooperative, cause: LifetimeTerminationRecovery},
		{name: "cooperative previous boot", assurance: LifetimeAssuranceCooperative, cause: LifetimeTerminationPreviousBoot},
		{name: "exact recovery", assurance: LifetimeAssuranceExact, cause: LifetimeTerminationRecovery},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := unboundWaitEvidence(t, tc.assurance, false, tc.cause)
			if err := ValidateLifetimeCompletionBinding(evidence.WorkerWait, evidence); err != nil {
				t.Fatalf("binding: %v", err)
			}
			closure, err := ResolveLifetimeClosure(evidence)
			if err != nil {
				t.Fatal(err)
			}
			if closure.Kind != LifetimeClosureRegisteredNative || closure.Reference != LifetimeClosureReferenceWorkerWait {
				t.Fatalf("closure = %+v, want registered native via worker Wait", closure)
			}
		})
	}
}

func TestLifetimeUnboundWorkerWaitStaysOpenWithoutTermination(t *testing.T) {
	evidence := unboundWaitEvidence(t, LifetimeAssuranceCooperative, false, LifetimeTerminationRecovery)
	evidence.Termination = nil
	closure, err := ResolveLifetimeClosure(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if closure.Closed() {
		t.Fatalf("closure = %+v, want open without empty-scope termination", closure)
	}
}

// A provider launch requires the worker's hello acknowledgement, which the
// guardian grants only after persisting the worker identity. A cooperative
// scope cannot independently rule launches out, so launches contradict an
// unbound Wait there.
func TestLifetimeUnboundWorkerWaitRejectsCooperativeLaunches(t *testing.T) {
	evidence := unboundWaitEvidence(t, LifetimeAssuranceCooperative, true, LifetimeTerminationRecovery)
	if err := ValidateLifetimeCompletionBinding(evidence.WorkerWait, evidence); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("binding = %v, want identity mismatch", err)
	}
	if _, err := ResolveLifetimeClosure(evidence); !errors.Is(err, ErrEvidenceFault) {
		t.Fatalf("closure = %v, want evidence fault", err)
	}
}

func TestLifetimeUnboundWorkerWaitRejectsPresentWorkerIdentity(t *testing.T) {
	evidence := unboundWaitEvidence(t, LifetimeAssuranceCooperative, false, LifetimeTerminationRecovery)
	worker := completionWorker(*evidence.Registration)
	evidence.Worker = &worker
	if err := ValidateLifetimeCompletionBinding(evidence.WorkerWait, evidence); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("binding = %v, want identity mismatch", err)
	}
}
