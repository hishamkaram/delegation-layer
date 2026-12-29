package infrastructure

import (
	"context"
	"errors"
	"maps"
	"os"
	"sync/atomic"
	"testing"
	"time"

	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	fixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// This component test protects the server's serving/initial-result boundary.
// Controlled completion handles here are not native Start/Wait evidence.
func TestRuntimeRestartInitialPendingKeepsExactReconciliationCallable(t *testing.T) {
	var calls, ordinary atomic.Int32
	pending := errors.New("fixture pending restart")
	done := make(chan struct{})
	host := &ownerServerTestHost{
		restart: func(_ context.Context, operation Operation, _ infralaunch.LaunchContext, from infrastartup.StartupReference, _ ResidentGuards, waits DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
			current, err := infrastartup.ReferenceStartup(operation.Intent())
			if err != nil {
				return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
			}
			if calls.Add(1) == 1 {
				if err = waits.RegisterDaemonWait(operation.Intent().Inputs.Root, 101, done); err != nil {
					return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{}, err
				}
				return infradisposition.Disposition{}, infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartSuccessorAccepted, Successor: current}, errors.Join(pending, context.DeadlineExceeded)
			}
			return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartReady, Successor: current}, nil
		},
		ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
			ordinary.Add(1)
			return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
		},
		classify: func(err error) infrapreparation.PreparationFailure {
			if err != nil {
				return infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending | infrapreparation.PreparationCauseDeadline}
			}
			return infrapreparation.PreparationFailure{}
		},
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: infrastartup.InitialRuntimeRestart})
	cancel, _, join := startRuntimeFixture(t, f)
	t.Cleanup(func() { close(done); cancel(); join() })
	select {
	case <-f.server.result.Done():
	case <-time.After(hanglimit.Duration):
		t.Fatal("initial pending result did not settle")
	}
	assertRuntimeRestartReconciliation(t, f, &calls, &ordinary)
}

func assertRuntimeRestartReconciliation(t *testing.T, f *ownerServerFixture, calls, ordinary *atomic.Int32) {
	t.Helper()
	initial := f.server.result.Read().Outcome
	if !f.server.keepsRuntimeReconciliation() || initial.RuntimeRestart.Phase != infrarestart.RuntimeRestartSuccessorAccepted || calls.Load() != 1 {
		t.Fatalf("initial expiry retired the matching owner: initial=%+v calls=%d", initial, calls.Load())
	}
	assertRuntimeRestartOrdinaryDenied(t, f, ordinary)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	reader := contextPassiveReader(t, f.entry.journal)
	prepared, err := infraclient.RequestBoundPreparation(ctx, reader, owner, infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial})
	if err != nil || prepared.RuntimeRestart.Phase != infrarestart.RuntimeRestartReady || prepared.Disposition.Kind != infradisposition.DispositionWarmReuse || calls.Load() != 2 {
		t.Fatalf("same owner could not reconcile without replaying initial work: %+v calls=%d err=%v", prepared, calls.Load(), err)
	}
	if f.server.result.Read().Outcome != initial || f.server.keepsRuntimeReconciliation() {
		t.Fatal("fresh reconciliation rewrote immutable initial result or retained ready gate")
	}
}

func assertRuntimeRestartOrdinaryDenied(t *testing.T, f *ownerServerFixture, ordinary *atomic.Int32) {
	t.Helper()
	if stop := f.server.commitOwnerStop(); stop != ownerframe.OwnerStopBusy {
		t.Fatalf("pending live Wait custody was abandoned: %s", stop)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	reader := contextPassiveReader(t, f.entry.journal)
	if observed, err := infraclient.ProbeOwner(ctx, reader); err != nil || observed != owner {
		t.Fatalf("matching resident stopped serving after initial expiry: %v", err)
	}
	blocked, err := infraclient.RequestBoundPreparation(ctx, reader, owner, infrapreparation.PreparationRequest{})
	if err != nil || blocked.Condition != infradisposition.PreparationBusy || ordinary.Load() != 0 {
		t.Fatalf("ordinary mutation crossed the restart gate: %+v calls=%d err=%v", blocked, ordinary.Load(), err)
	}
}

func TestRuntimeRestartJoinedFaultDoesNotRetainRetryAuthority(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	from := f.request(t, ownerframe.OwnerStatus).Owner
	accepted := infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationPending, RuntimeRestart: infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartDaemonClosed}}
	f.server.observeRuntimePreparation(from, accepted, nil)
	if !f.server.keepsRuntimeReconciliation() {
		t.Fatal("valid accepted observation did not gate admission")
	}
	accepted.Failure = infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending, IndependentFault: true}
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
	from := f.request(t, ownerframe.OwnerStatus).Owner
	f.server.observeRuntimePreparation(from, infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationOK, RuntimeRestart: infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartDaemonClosed}}, nil)
	if stop := f.server.commitOwnerStop(); stop != ownerframe.OwnerStopAccepted {
		t.Fatalf("closed predecessor without active Wait could not release serving: %s", stop)
	}
}

func TestRuntimeRestartEmptyPendingUsesValidatedInitialPurpose(t *testing.T) {
	for _, test := range []struct {
		name      string
		condition infradisposition.PreparationCondition
		failure   infrapreparation.PreparationFailure
		cause     error
	}{
		{"pending", infradisposition.PreparationPending, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending}, infraprotocol.ErrOwnerPending},
		{"busy", infradisposition.PreparationBusy, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeQuiescenceBusy}, infraprotocol.ErrOwnerBusy},
		{"timeout", infradisposition.PreparationTimeout, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseDeadline}, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkRuntimeRestartEmptyPending(t, test.condition, test.failure, test.cause)
		})
	}
}

func checkRuntimeRestartEmptyPending(t *testing.T, condition infradisposition.PreparationCondition, failure infrapreparation.PreparationFailure, cause error) {
	t.Helper()
	var calls, ordinary atomic.Int32
	host := &ownerServerTestHost{
		restart: func(_ context.Context, operation Operation, _ infralaunch.LaunchContext, from infrastartup.StartupReference, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
			calls.Add(1)
			current, err := infrastartup.ReferenceStartup(operation.Intent())
			return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, infrarestart.RuntimeRestartReport{From: from, Phase: infrarestart.RuntimeRestartReady, Successor: current}, err
		},
		ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
			ordinary.Add(1)
			return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
		},
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: infrastartup.InitialRuntimeRestart})
	from := f.entry.operation.Intent().Inputs.Initial.RestartFrom
	f.server.observeRuntimePreparation(from, infrapreparation.PreparationOutcome{Condition: condition, Failure: failure}, cause)
	if !f.server.keepsRuntimeReconciliation() {
		t.Fatal("safe empty-report result lost the validated restart purpose")
	}
	f.start()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	reader := contextPassiveReader(t, f.entry.journal)
	blocked, err := infraclient.RequestBoundPreparation(ctx, reader, owner, infrapreparation.PreparationRequest{})
	if err != nil || blocked.Condition != infradisposition.PreparationBusy || ordinary.Load() != 0 {
		t.Fatalf("ordinary mutation crossed the empty-report restart fence: %+v calls=%d err=%v", blocked, ordinary.Load(), err)
	}
	wrong := f.entry.operation.Intent().Inputs.Initial
	wrong.RestartFrom = differentRuntimeRestartReference(t, wrong.RestartFrom)
	refused, wrongErr := infraclient.RequestBoundPreparation(ctx, reader, owner, infrapreparation.PreparationRequest{Operation: wrong})
	if wrongErr != nil || refused.Condition == infradisposition.PreparationOK || calls.Load() != 0 {
		t.Fatalf("unmatched restart reached the host: %+v calls=%d err=%v", refused, calls.Load(), wrongErr)
	}
	prepared, err := infraclient.RequestBoundPreparation(ctx, reader, owner, infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial})
	if err != nil || prepared.RuntimeRestart.Phase != infrarestart.RuntimeRestartReady || calls.Load() != 1 || f.server.keepsRuntimeReconciliation() {
		t.Fatalf("matching purpose did not reconcile to ready: %+v calls=%d err=%v", prepared, calls.Load(), err)
	}
}

func TestRuntimeRestartEmptyFaultClosesWithoutPriorFence(t *testing.T) {
	for _, test := range []struct {
		name      string
		condition infradisposition.PreparationCondition
		failure   infrapreparation.PreparationFailure
		retained  bool
	}{
		{"fault with observation leaf", infradisposition.PreparationFault, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseDeadline}, false},
		{"independent timeout", infradisposition.PreparationTimeout, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseDeadline, IndependentFault: true}, false},
		{"independent pending", infradisposition.PreparationPending, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending, IndependentFault: true}, false},
		{"retained pending", infradisposition.PreparationPending, infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialRuntimeRestart})
			from := f.entry.operation.Intent().Inputs.Initial.RestartFrom
			cause := context.DeadlineExceeded
			if test.failure.IndependentFault {
				cause = errors.Join(cause, os.ErrPermission)
			}
			if test.retained {
				cause = newRetainedPreparationTestError(t, f.root)
			}
			f.server.observeRuntimePreparation(from, infrapreparation.PreparationOutcome{Condition: test.condition, Failure: test.failure}, cause)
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
				selection.initial = infrastartup.InitialRuntimeRestart
			}
			f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, selection)
			from := f.request(t, ownerframe.OwnerStatus).Owner
			if wrongFrom {
				from = differentRuntimeRestartReference(t, f.entry.operation.Intent().Inputs.Initial.RestartFrom)
			}
			f.server.observeRuntimePreparation(from, infrapreparation.PreparationOutcome{Condition: infradisposition.PreparationPending, Failure: infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending}}, infraprotocol.ErrOwnerPending)
			if f.server.keepsRuntimeReconciliation() || f.server.isClosing() {
				t.Fatal("empty pending result changed an unrelated original purpose")
			}
		})
	}
}

func differentRuntimeRestartReference(t *testing.T, from infrastartup.StartupReference) infrastartup.StartupReference {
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

// The host owns classification of the domain leaf. These Unix RPC tests check
// its typed boundary without importing the supervisor's implementation owner.
func TestRuntimeRestartPendingOwnPreparationIsRetryableOnlyForPureCause(t *testing.T) {
	pending := errors.New("host runtime restart pending")
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "pure", true: "joined storage fault"}[mixed], func(t *testing.T) {
			failure := infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending, IndependentFault: mixed}
			cause := pending
			want := ownerframe.OwnerPending
			if mixed {
				cause = errors.Join(cause, os.ErrPermission)
				want = ownerframe.OwnerFault
			}
			var calls atomic.Int32
			f := newOwnerServerFixture(t, &ownerServerTestHost{
				ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
					calls.Add(1)
					return infradisposition.Disposition{}, cause
				},
				classify: func(error) infrapreparation.PreparationFailure { return failure },
			})
			before := producerBudgetTree(t, f.root)
			request := f.request(t, ownerframe.OwnerEnsureOwn)
			f.start()
			connection := f.dial(t)
			if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
				t.Fatal(err)
			}
			reply := readServerReply(t, connection)
			if reply.Code != want || reply.Failure != failure || reply.Startup != request.Owner || reply.Disposition != (infradisposition.Disposition{}) || calls.Load() != 1 {
				t.Fatalf("pending cause lost or joined fault hidden: calls=%d reply=%+v", calls.Load(), reply)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.root)) {
				t.Fatal("refused own preparation changed retained state")
			}
		})
	}
}

func TestRuntimeRestartPendingOtherRootRefusesBeforeStartupAcceptance(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "pure", true: "joined storage fault"}[mixed], func(t *testing.T) {
			exerciseRuntimeRestartOtherRootRefusal(t, mixed)
		})
	}
}

func exerciseRuntimeRestartOtherRootRefusal(t *testing.T, mixed bool) {
	t.Helper()
	target := producerFixture(t)
	selected, _, err := target.journal.stageContext(t.Context(), target.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	releaseProducerFixtureLease(t, target)
	before := fixturestore.SnapshotStore(t, target.journal.pin.Root())
	cause := errors.New("host runtime restart pending")
	want := ownerframe.OwnerBusy
	if mixed {
		cause = errors.Join(cause, os.ErrPermission)
		want = ownerframe.OwnerFault
	}
	var callbacks atomic.Int32
	f := newOwnerServerFixture(t, &ownerServerTestHost{
		establish: func(_ context.Context, store *taskdir.Store, initial infrastartup.InitialOperation) error {
			callbacks.Add(1)
			if store.Root != target.journal.pin.Root() || initial != (infrastartup.InitialOperation{}) {
				t.Error("producer fence received a different target or initial purpose")
			}
			return cause
		},
		classify: func(error) infrapreparation.PreparationFailure {
			return infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseRuntimeRestartPending, IndependentFault: mixed}
		},
	})
	request := f.request(t, ownerframe.OwnerEnsureOther)
	request.Target = infraorigin.Record{Root: target.journal.pin.Root(), RootID: target.journal.pin.RootID()}
	request.Context = selected
	f.start()
	connection := f.dial(t)
	if err = ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != want || reply.Startup != (infrastartup.StartupReference{}) || reply.InitialResultFor != (infrastartup.StartupReference{}) || callbacks.Load() != 1 {
		t.Fatalf("preacceptance refusal invented startup or lost busy: calls=%d reply=%+v", callbacks.Load(), reply)
	}
	after := fixturestore.SnapshotStore(t, target.journal.pin.Root())
	if !maps.Equal(before, after) {
		t.Fatal("refused other-root establishment staged an intent or changed target state")
	}
}
