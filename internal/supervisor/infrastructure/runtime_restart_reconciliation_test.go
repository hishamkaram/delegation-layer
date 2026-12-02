package infrastructure

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// This component test protects the server's serving/initial-result boundary.
// Controlled completion handles here are not native Start/Wait evidence.
func TestRuntimeRestartInitialPendingKeepsExactReconciliationCallable(t *testing.T) {
	var calls, ordinary atomic.Int32
	pending := errors.New("fixture pending restart")
	done := make(chan struct{})
	host := &ownerServerTestHost{
		restart: func(_ context.Context, operation Operation, _ LaunchContext, from StartupReference, _ ResidentGuards, waits DaemonWaitOwner) (Disposition, RuntimeRestartReport, error) {
			current, err := ReferenceStartup(operation.Intent())
			if err != nil {
				return Disposition{}, RuntimeRestartReport{}, err
			}
			if calls.Add(1) == 1 {
				if err = waits.RegisterDaemonWait(operation.Intent().Inputs.Root, 101, done); err != nil {
					return Disposition{}, RuntimeRestartReport{}, err
				}
				return Disposition{}, RuntimeRestartReport{From: from, Phase: RuntimeRestartSuccessorAccepted, Successor: current}, errors.Join(pending, context.DeadlineExceeded)
			}
			return Disposition{Kind: DispositionWarmReuse}, RuntimeRestartReport{From: from, Phase: RuntimeRestartReady, Successor: current}, nil
		},
		ensure: func(context.Context, Operation, LaunchContext, DaemonStartGuard, DaemonWaitOwner) (Disposition, error) {
			ordinary.Add(1)
			return Disposition{Kind: DispositionWarmReuse}, nil
		},
		classify: func(err error) PreparationFailure {
			if err != nil {
				return PreparationFailure{Causes: PreparationCauseRuntimeRestartPending | PreparationCauseDeadline}
			}
			return PreparationFailure{}
		},
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: InitialRuntimeRestart})
	cancel, _, join := startRuntimeFixture(t, f)
	t.Cleanup(func() { close(done); cancel(); join() })
	select {
	case <-f.server.initialDone:
	case <-time.After(5 * time.Second):
		t.Fatal("initial pending result did not settle")
	}
	assertRuntimeRestartReconciliation(t, f, &calls, &ordinary)
}

func assertRuntimeRestartReconciliation(t *testing.T, f *ownerServerFixture, calls, ordinary *atomic.Int32) {
	t.Helper()
	initial := f.server.initialOutcome
	if !f.server.keepsRuntimeReconciliation() || initial.RuntimeRestart.Phase != RuntimeRestartSuccessorAccepted || calls.Load() != 1 {
		t.Fatalf("initial expiry retired the matching owner: initial=%+v calls=%d", initial, calls.Load())
	}
	assertRuntimeRestartOrdinaryDenied(t, f, ordinary)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner := f.request(t, ownerStatus).Owner
	reader := contextPassiveReader(t, f.entry.journal)
	prepared, err := RequestBoundPreparation(ctx, reader, owner, PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial})
	if err != nil || prepared.RuntimeRestart.Phase != RuntimeRestartReady || prepared.Disposition.Kind != DispositionWarmReuse || calls.Load() != 2 {
		t.Fatalf("same owner could not reconcile without replaying initial work: %+v calls=%d err=%v", prepared, calls.Load(), err)
	}
	if f.server.initialOutcome != initial || f.server.keepsRuntimeReconciliation() {
		t.Fatal("fresh reconciliation rewrote immutable initial result or retained ready gate")
	}
}

func assertRuntimeRestartOrdinaryDenied(t *testing.T, f *ownerServerFixture, ordinary *atomic.Int32) {
	t.Helper()
	if stop := f.server.commitOwnerStop(); stop != ownerStopBusy {
		t.Fatalf("pending live Wait custody was abandoned: %s", stop)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner := f.request(t, ownerStatus).Owner
	reader := contextPassiveReader(t, f.entry.journal)
	if observed, err := ProbeOwner(ctx, reader); err != nil || observed != owner {
		t.Fatalf("matching resident stopped serving after initial expiry: %v", err)
	}
	blocked, err := RequestBoundPreparation(ctx, reader, owner, PreparationRequest{})
	if err != nil || blocked.Condition != PreparationBusy || ordinary.Load() != 0 {
		t.Fatalf("ordinary mutation crossed the restart gate: %+v calls=%d err=%v", blocked, ordinary.Load(), err)
	}
}

func TestRuntimeRestartJoinedFaultDoesNotRetainRetryAuthority(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	from := f.request(t, ownerStatus).Owner
	accepted := PreparationOutcome{Condition: PreparationPending, RuntimeRestart: RuntimeRestartReport{From: from, Phase: RuntimeRestartDaemonClosed}}
	f.server.observeRuntimePreparation(from, accepted, nil)
	if !f.server.keepsRuntimeReconciliation() {
		t.Fatal("valid accepted observation did not gate admission")
	}
	accepted.Failure = PreparationFailure{Causes: PreparationCauseRuntimeRestartPending, IndependentFault: true}
	f.server.observeRuntimePreparation(from, accepted, errors.Join(context.DeadlineExceeded, os.ErrPermission))
	if f.server.keepsRuntimeReconciliation() || !f.server.isClosing() {
		t.Fatal("joined storage fault was hidden by the pending report")
	}
}

func TestRuntimeRestartDaemonClosedWithoutActiveWaitCanRetire(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	from := f.request(t, ownerStatus).Owner
	f.server.observeRuntimePreparation(from, PreparationOutcome{Condition: PreparationOK, RuntimeRestart: RuntimeRestartReport{From: from, Phase: RuntimeRestartDaemonClosed}}, nil)
	if stop := f.server.commitOwnerStop(); stop != ownerStopAccepted {
		t.Fatalf("closed predecessor without active Wait could not release serving: %s", stop)
	}
}

func TestRuntimeRestartEmptyPendingUsesValidatedInitialPurpose(t *testing.T) {
	for _, test := range []struct {
		name      string
		condition PreparationCondition
		failure   PreparationFailure
		cause     error
	}{
		{"pending", PreparationPending, PreparationFailure{Causes: PreparationCauseRuntimeRestartPending}, ErrOwnerPending},
		{"busy", PreparationBusy, PreparationFailure{Causes: PreparationCauseRuntimeQuiescenceBusy}, ErrOwnerBusy},
		{"timeout", PreparationTimeout, PreparationFailure{Causes: PreparationCauseDeadline}, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkRuntimeRestartEmptyPending(t, test.condition, test.failure, test.cause)
		})
	}
}

func checkRuntimeRestartEmptyPending(t *testing.T, condition PreparationCondition, failure PreparationFailure, cause error) {
	t.Helper()
	var calls, ordinary atomic.Int32
	host := &ownerServerTestHost{
		restart: func(_ context.Context, operation Operation, _ LaunchContext, from StartupReference, _ ResidentGuards, _ DaemonWaitOwner) (Disposition, RuntimeRestartReport, error) {
			calls.Add(1)
			current, err := ReferenceStartup(operation.Intent())
			return Disposition{Kind: DispositionWarmReuse}, RuntimeRestartReport{From: from, Phase: RuntimeRestartReady, Successor: current}, err
		},
		ensure: func(context.Context, Operation, LaunchContext, DaemonStartGuard, DaemonWaitOwner) (Disposition, error) {
			ordinary.Add(1)
			return Disposition{Kind: DispositionWarmReuse}, nil
		},
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: InitialRuntimeRestart})
	from := f.entry.operation.Intent().Inputs.Initial.RestartFrom
	f.server.observeRuntimePreparation(from, PreparationOutcome{Condition: condition, Failure: failure}, cause)
	if !f.server.keepsRuntimeReconciliation() {
		t.Fatal("safe empty-report result lost the validated restart purpose")
	}
	f.start()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner := f.request(t, ownerStatus).Owner
	reader := contextPassiveReader(t, f.entry.journal)
	blocked, err := RequestBoundPreparation(ctx, reader, owner, PreparationRequest{})
	if err != nil || blocked.Condition != PreparationBusy || ordinary.Load() != 0 {
		t.Fatalf("ordinary mutation crossed the empty-report restart fence: %+v calls=%d err=%v", blocked, ordinary.Load(), err)
	}
	wrong := f.entry.operation.Intent().Inputs.Initial
	wrong.RestartFrom = differentRuntimeRestartReference(t, wrong.RestartFrom)
	refused, wrongErr := RequestBoundPreparation(ctx, reader, owner, PreparationRequest{Operation: wrong})
	if wrongErr != nil || refused.Condition == PreparationOK || calls.Load() != 0 {
		t.Fatalf("unmatched restart reached the host: %+v calls=%d err=%v", refused, calls.Load(), wrongErr)
	}
	prepared, err := RequestBoundPreparation(ctx, reader, owner, PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial})
	if err != nil || prepared.RuntimeRestart.Phase != RuntimeRestartReady || calls.Load() != 1 || f.server.keepsRuntimeReconciliation() {
		t.Fatalf("matching purpose did not reconcile to ready: %+v calls=%d err=%v", prepared, calls.Load(), err)
	}
}

func TestRuntimeRestartEmptyFaultClosesWithoutPriorFence(t *testing.T) {
	for _, test := range []struct {
		name      string
		condition PreparationCondition
		failure   PreparationFailure
		retained  bool
	}{
		{"fault with observation leaf", PreparationFault, PreparationFailure{Causes: PreparationCauseDeadline}, false},
		{"independent timeout", PreparationTimeout, PreparationFailure{Causes: PreparationCauseDeadline, IndependentFault: true}, false},
		{"independent pending", PreparationPending, PreparationFailure{Causes: PreparationCauseRuntimeRestartPending, IndependentFault: true}, false},
		{"retained pending", PreparationPending, PreparationFailure{Causes: PreparationCauseRuntimeRestartPending}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: InitialRuntimeRestart})
			from := f.entry.operation.Intent().Inputs.Initial.RestartFrom
			cause := context.DeadlineExceeded
			if test.failure.IndependentFault {
				cause = errors.Join(cause, os.ErrPermission)
			}
			if test.retained {
				cause = newRetainedPreparationTestError(t, f.root)
			}
			f.server.observeRuntimePreparation(from, PreparationOutcome{Condition: test.condition, Failure: test.failure}, cause)
			if !f.server.isClosing() || f.server.keepsRuntimeReconciliation() {
				t.Fatal("empty-report independent fault retained resident retry authority")
			}
		})
	}
}

func TestRuntimeRestartEmptyPendingDoesNotInventAnotherPurpose(t *testing.T) {
	for _, wrongFrom := range []bool{false, true} {
		t.Run(map[bool]string{false: "original ordinary owner", true: "different restart"}[wrongFrom], func(t *testing.T) {
			selection := ownerServerFixtureSelection{}
			if wrongFrom {
				selection.initial = InitialRuntimeRestart
			}
			f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, selection)
			from := f.request(t, ownerStatus).Owner
			if wrongFrom {
				from = differentRuntimeRestartReference(t, f.entry.operation.Intent().Inputs.Initial.RestartFrom)
			}
			f.server.observeRuntimePreparation(from, PreparationOutcome{Condition: PreparationPending, Failure: PreparationFailure{Causes: PreparationCauseRuntimeRestartPending}}, ErrOwnerPending)
			if f.server.keepsRuntimeReconciliation() || f.server.isClosing() {
				t.Fatal("empty pending result changed an unrelated original purpose")
			}
		})
	}
}

func differentRuntimeRestartReference(t *testing.T, from StartupReference) StartupReference {
	t.Helper()
	if err := from.Validate(); err != nil {
		t.Fatal(err)
	}
	first := "a"
	if from.Epoch[0] == 'a' {
		first = "b"
	}
	from.Epoch = first + from.Epoch[1:]
	return from
}
