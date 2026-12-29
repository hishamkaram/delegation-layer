package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnerInitialDispatcherAndExplicitReplay(t *testing.T) {
	for _, kind := range []infrastartup.InitialOperationKind{infrastartup.InitialPrepareContinuation, infrastartup.InitialRecoverSaved, infrastartup.InitialMigrateOwn} {
		t.Run(string(kind), func(t *testing.T) { exerciseOwnerInitialReplay(t, kind) })
	}
}

func exerciseOwnerInitialReplay(t *testing.T, kind infrastartup.InitialOperationKind) {
	t.Helper()
	var calls, own atomic.Int32
	var expected infralaunch.LaunchContext
	var expectedSource infrabinding.SavedBindingSource
	check := func(selected infralaunch.LaunchContext, executed infrastartup.InitialOperationKind) {
		if executed != kind {
			t.Errorf("initial %s dispatched %s", kind, executed)
		}
		calls.Add(1)
		if !slices.Equal(selected.ControlEnvironment, expected.ControlEnvironment) || selected.Root != expected.Root {
			t.Error("initial operation changed accepted context")
		}
	}
	host := &ownerServerTestHost{
		ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
			own.Add(1)
			return infradisposition.Disposition{}, errors.New("non-Own initial operation dispatched Own")
		},
		continuation: func(_ context.Context, _ Operation, c infralaunch.LaunchContext, source infrabinding.SavedBindingSource, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
			check(c, infrastartup.InitialPrepareContinuation)
			if source != expectedSource {
				t.Error("continuation changed the accepted source")
			}
			return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
		},
		recoverSaved: func(_ context.Context, _ Operation, c infralaunch.LaunchContext, _ infrabinding.SavedBindingSource, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
			check(c, infrastartup.InitialRecoverSaved)
			return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
		},
		manual: func(_ context.Context, _ Operation, c infralaunch.LaunchContext, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
			check(c, infrastartup.InitialMigrateOwn)
			return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationNotInitialized, Legacy: infrapreparation.ManualMigrationLegacyNotPresent, Active: infrapreparation.ManualMigrationActiveNone}, nil
		},
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: kind})
	expected = f.birthContext(t)
	expectedSource = f.entry.operation.Intent().Inputs.Initial.Source
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	expectedOwner := f.request(t, ownerframe.OwnerStatus).Owner
	request := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial, InitialResultFor: expectedOwner}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var first infrapreparation.PreparationOutcome
	for _, selected := range []infralaunch.LaunchContextReference{{}, f.entry.operation.defaultContextReference()} {
		request.Context = selected
		outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), expectedOwner, request)
		if err != nil || outcome.Condition != infradisposition.PreparationOK || outcome.Startup != expectedOwner {
			t.Fatalf("initial replay lost outcome: %v %v", outcome, err)
		}
		if first == (infrapreparation.PreparationOutcome{}) {
			first = outcome
		} else if first != outcome {
			t.Fatal("zero and explicit default did not select the same immutable result")
		}
	}
	if calls.Load() != 1 || own.Load() != 0 {
		t.Fatalf("initial operation repeated or called Own: calls=%d own=%d", calls.Load(), own.Load())
	}
}

func TestOwnerFreshSavedAfterFailureRunsAgain(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
		if calls.Add(1) == 2 {
			return infradisposition.Disposition{}, io.ErrUnexpectedEOF
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	request := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial}
	for _, condition := range []infradisposition.PreparationCondition{infradisposition.PreparationFault, infradisposition.PreparationOK} {
		outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, request)
		if err != nil || outcome.Condition != condition {
			t.Fatalf("fresh request reused an old result: outcome=%v err=%v", outcome, err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("fresh identical subjects did not rerun: %d", calls.Load())
	}
}

func TestOwnerReplaySelectorRefusedBeforeDialOrHost(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	wrong := f.auth.Request.Owner
	wrong.Sequence++
	if _, err := infraclient.RequestBoundPreparation(ctx, f.reader, f.auth.Request.Owner, infrapreparation.PreparationRequest{InitialResultFor: wrong}); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("wrong selector not refused: %v", err)
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
	var calls atomic.Int32
	b := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	b.start()
	owner := b.request(t, ownerframe.OwnerStatus).Owner
	selection := infrapreparation.PreparationRequest{Operation: b.entry.operation.Intent().Inputs.Initial, InitialResultFor: owner}
	selection.Operation.Source.OwnerID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, b.entry.journal), owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationRefused || calls.Load() != 0 {
		t.Fatalf("wrong replay subject reached host: outcome=%v calls=%d err=%v", outcome, calls.Load(), err)
	}
}

func TestOwnerEarlyInitialExitClosesReplayCompletion(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.server.prepareInitial(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("early cancellation lost: %v", err)
	}
	select {
	case <-f.server.result.Done():
	default:
		t.Fatal("pre-registration exit left replay completion open")
	}
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	replay, cancelReplay := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelReplay()
	outcome, err := infraclient.RequestBoundPreparation(replay, contextPassiveReader(t, f.entry.journal), owner, infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial, InitialResultFor: owner})
	if err != nil || outcome.Condition != infradisposition.PreparationFault || outcome.Failure.Causes&infrapreparation.PreparationCauseCanceled == 0 {
		t.Fatalf("early error lost from retained outcome: %v %v", outcome, err)
	}
}

func startOwnerInitialTest(t *testing.T, f *ownerServerFixture, release func()) func() error {
	t.Helper()
	done := make(chan error, 1)
	var once sync.Once
	var result error
	join := func() error {
		once.Do(func() {
			select {
			case result = <-done:
			case <-time.After(hanglimit.Duration):
				f.retain = true
				t.Error("initial actor did not join")
				result = context.DeadlineExceeded
			}
		})
		return result
	}
	t.Cleanup(func() {
		if release != nil {
			release()
		}
		if err := join(); err != nil {
			t.Logf("initial outcome: %v", err)
		}
	})
	go func() { _, err := f.server.prepareInitial(t.Context()); done <- err }()
	return join
}

func TestOwnerReplayTimeoutDoesNotCancelInitial(t *testing.T) {
	entered := make(chan context.Context, 1)
	expired := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var calls atomic.Int32
	host := &ownerServerTestHost{recoverSaved: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infrabinding.SavedBindingSource, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		entered <- ctx
		<-release
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	host.classify = func(err error) infrapreparation.PreparationFailure {
		if errors.Is(err, context.DeadlineExceeded) {
			select {
			case expired <- struct{}{}:
			default:
			}
		}
		return host.componentEntryHost.ClassifyPreparation(err)
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	join := startOwnerInitialTest(t, f, unblock)
	initial := awaitOwnerServerHost(t, entered)
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	request := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial, InitialResultFor: owner}
	reader := contextPassiveReader(t, f.entry.journal)
	// Authentication and admission share the replay deadline. Allow the
	// same RPC budget as the retry, then verify the server's waiter expired.
	const replayBudget = 5 * time.Second
	waiter, cancelWaiter := context.WithTimeout(t.Context(), replayBudget)
	outcome, err := infraclient.RequestBoundPreparation(waiter, reader, owner, request)
	cancelWaiter()
	if !errors.Is(err, context.DeadlineExceeded) && outcome.Condition != infradisposition.PreparationTimeout {
		t.Fatalf("replay wait did not time out: outcome=%v err=%v", outcome, err)
	}
	select {
	case <-expired:
	case <-time.After(hanglimit.Duration):
		t.Fatal("request did not reach the initial-outcome wait boundary")
	}
	if initial.Err() != nil || calls.Load() != 1 {
		t.Fatalf("request timeout canceled or reran initial: ctx=%v calls=%d", initial.Err(), calls.Load())
	}
	unblock()
	if err = join(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), replayBudget)
	defer cancel()
	outcome, err = infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, request)
	if err != nil || outcome.Condition != infradisposition.PreparationOK || calls.Load() != 1 {
		t.Fatalf("initial outcome lost after timed-out waiter: outcome=%v calls=%d err=%v", outcome, calls.Load(), err)
	}
}

func TestOwnerOwnInitialSuccessSelectorRetainsLegacyRerun(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, f.entry.journal), owner, infrapreparation.PreparationRequest{InitialResultFor: owner})
	if err != nil || outcome.Condition != infradisposition.PreparationOK || calls.Load() != 2 {
		t.Fatalf("Own selector changed legacy success behavior: calls=%d outcome=%v err=%v", calls.Load(), outcome, err)
	}
}

func TestOwnerInitialFailureBufferedReplySurvivesTerminalEndpointClosure(t *testing.T) {
	for _, failure := range []infrapreparation.PreparationFailure{
		{Causes: infrapreparation.PreparationCausePrivateMigrationRequired | infrapreparation.PreparationCauseBinding, Reason: infrapreparation.PreparationReasonStateUnreadable, IndependentFault: true},
		{Causes: infrapreparation.PreparationCauseBinding | infrapreparation.PreparationCauseEndpointRefused, Reason: infrapreparation.PreparationReasonEndpointRefusedLive, IndependentFault: true},
	} {
		t.Run(string(failure.Reason), func(t *testing.T) { exerciseOwnerBufferedTerminalReply(t, failure) })
	}
}

func exerciseOwnerBufferedTerminalReply(t *testing.T, failure infrapreparation.PreparationFailure) {
	t.Helper()
	var calls atomic.Int32
	cause := errors.Join(errors.New("opaque preparation failure"), io.ErrUnexpectedEOF)
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
			calls.Add(1)
			return infradisposition.Disposition{}, cause
		},
		classify: func(error) infrapreparation.PreparationFailure { return failure },
	}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved, deadline: time.Now().Add(8 * time.Second)})
	intent, assumption, publication, _, err := f.server.readResident(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request := f.request(t, ownerframe.OwnerRecoverSaved)
	request.Source = intent.Inputs.Initial.Source
	request.InitialResultFor = request.Owner
	pin := f.entry.journal.pin
	reader := contextPassiveReader(t, f.entry.journal)
	connection := f.dial(t)
	if err = peerauth.Peer(t.Context(), connection, intent, assumption, publication); err != nil {
		t.Fatal(err)
	}
	if err = ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	_, done, join := startOwnerRuntimeTest(t, f)
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("terminal initial result did not finish serving")
	}
	if err = join(); !errors.Is(err, cause) {
		t.Fatalf("runtime lost original preparation graph: %v", err)
	}
	if _, statErr := os.Lstat(publication.Endpoint.Path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("fixture must prove canonical endpoint closure: %v", statErr)
	}
	reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(connection))
	if err != nil {
		t.Fatalf("full buffered reply lost after server closure: %v", err)
	}
	if err = peerauth.Reply(intent, assumption, publication, request, reply); err != nil {
		t.Fatal(err)
	}
	if reply.Code != ownerframe.OwnerFault || reply.Failure != failure || !reply.Failure.IndependentFault || calls.Load() != 1 {
		t.Fatalf("classified initial failure lost: calls=%d reply=%v", calls.Load(), reply)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err = ownerrpc.VerifyReplyRecords(ctx, reader, pin, request, reply); err != nil {
		t.Fatalf("verified failure incorrectly requires a retired endpoint: %v", err)
	}
}

func startOwnerRuntimeTest(t *testing.T, f *ownerServerFixture) (context.CancelFunc, <-chan struct{}, func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var result error
	var once sync.Once
	join := func() error {
		once.Do(func() {
			select {
			case <-done:
				f.expectedCleanupFault = result
				f.server = nil
			case <-time.After(hanglimit.Duration):
				f.retain = true
				t.Error("runtime actors failed to join")
				result = context.DeadlineExceeded
			}
		})
		return result
	}
	t.Cleanup(func() {
		cancel()
		if err := join(); err != nil {
			t.Logf("runtime outcome: %v", err)
		}
	})
	go func() { result = runResidentServer(ctx, f.server); close(done) }()
	return cancel, done, join
}

func TestOwnerTerminalHandoffRejectsFreshMismatchAndStatusWithoutHost(t *testing.T) {
	var calls atomic.Int32
	failure := infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseBinding, Reason: infrapreparation.PreparationReasonEndpointRefusedLive, IndependentFault: true}
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
			calls.Add(1)
			return infradisposition.Disposition{}, io.ErrUnexpectedEOF
		},
		classify: func(error) infrapreparation.PreparationFailure { return failure },
	}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	if _, err := f.server.prepareInitial(t.Context()); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reader := contextPassiveReader(t, f.entry.journal)
	selection := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial}
	outcome, err := infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationBusy {
		t.Fatalf("fresh handoff request was admitted: %v %v", outcome, err)
	}
	selection.InitialResultFor = owner
	selection.Operation.Source.OwnerID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	outcome, err = infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationRefused {
		t.Fatalf("explicit mismatched replay selector was not refused: %v %v", outcome, err)
	}
	select {
	case <-f.server.result.Delivered():
		t.Fatal("wrong replay subject consumed the terminal handoff")
	default:
	}
	if _, err = infraclient.ProbeOwner(ctx, reader); !errors.Is(err, infraprotocol.ErrOwnerBusy) {
		t.Fatalf("status during handoff did not return busy: %v", err)
	}
	selection.Operation = f.entry.operation.Intent().Inputs.Initial
	outcome, err = infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationFault || outcome.Failure != failure || calls.Load() != 1 {
		t.Fatalf("exact handoff outcome lost/reran: %v calls=%d err=%v", outcome, calls.Load(), err)
	}
}

func TestOwnerUndeliveredHandoffEndsAtOriginalDeadline(t *testing.T) {
	entered := make(chan context.Context, 1)
	var calls atomic.Int32
	deadline := time.Now().Add(2 * time.Second)
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infrabinding.SavedBindingSource, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		entered <- ctx
		return infradisposition.Disposition{}, io.ErrUnexpectedEOF
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved, deadline: deadline})
	_, done, join := startOwnerRuntimeTest(t, f)
	initial := awaitOwnerServerHost(t, entered)
	if actual, finite := initial.Deadline(); !finite || !actual.Equal(deadline) {
		t.Fatal("handoff renewed original initial deadline")
	}
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("undelivered initial failure outlived original deadline")
	}
	if err := join(); !errors.Is(err, io.ErrUnexpectedEOF) || time.Now().Before(deadline) || calls.Load() != 1 {
		t.Fatalf("wrong handoff closure: calls=%d err=%v", calls.Load(), err)
	}
}

func TestOwnerInvalidInitialClassificationClosesWithoutHandoff(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{
		recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
			return infradisposition.Disposition{}, io.ErrUnexpectedEOF
		},
		classify: func(error) infrapreparation.PreparationFailure {
			return infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauses(1 << 31)}
		},
	}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	_, done, join := startOwnerRuntimeTest(t, f)
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("invalid classification entered terminal handoff")
	}
	if err := join(); !errors.Is(err, infraorigin.ErrIdentity) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("invalid classification lost source graph: %v", err)
	}
}

func TestOwnerRetainedInitialBusyClosesAndRetainsActualGraph(t *testing.T) {
	var retained *retainedPreparationTestError
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{}, retained
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	retained = newRetainedPreparationTestError(t, f.root)
	retained.cause = task.ErrLockBusy
	_, done, join := startOwnerRuntimeTest(t, f)
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("retained busy entered terminal handoff")
	}
	err := join()
	var actual *retainedPreparationTestError
	if !errors.As(err, &actual) || actual != retained {
		t.Fatalf("runtime discarded actual retained owner: %v", err)
	}
	retained.assertLeaseHeld(t, t.Context())
}

func TestOwnerInitialFailureDrainsBothAdmittedReplayWriters(t *testing.T) {
	entered := make(chan context.Context, 1)
	initialRelease := make(chan struct{})
	firstRelease := make(chan struct{})
	secondRelease := make(chan struct{})
	var initialOnce, firstOnce, secondOnce sync.Once
	releaseInitial := func() { initialOnce.Do(func() { close(initialRelease) }) }
	releaseFirst := func() { firstOnce.Do(func() { close(firstRelease) }) }
	releaseSecond := func() { secondOnce.Do(func() { close(secondRelease) }) }
	releaseAll := func() { releaseInitial(); releaseFirst(); releaseSecond() }
	var calls atomic.Int32
	var cleaned atomic.Bool
	failure := infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCausePrivateMigrationRequired, Reason: infrapreparation.PreparationReasonObservationFailed, IndependentFault: true}
	host := &ownerServerTestHost{
		recoverSaved: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infrabinding.SavedBindingSource, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
			defer cleaned.Store(true)
			calls.Add(1)
			entered <- ctx
			<-initialRelease
			return infradisposition.Disposition{}, io.ErrUnexpectedEOF
		},
		classify: func(error) infrapreparation.PreparationFailure {
			if !cleaned.Load() {
				t.Error("classified before host cleanup returned")
			}
			return failure
		},
	}
	f := newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	first, firstServer, firstWork := admitOwnerReplayForTest(t, f, ctx)
	second, secondServer, secondWork := admitOwnerReplayForTest(t, f, ctx)
	writing := make(chan int, 2)
	f.server.writeReply = func(connection *net.UnixConn, reply ownerframe.OwnerReply) error {
		if connection == firstServer {
			writing <- 1
			<-firstRelease
		} else {
			writing <- 2
			<-secondRelease
		}
		return ownerframe.WriteOwnerFrame(connection, reply)
	}
	_, done, joinRuntime := startOwnerRuntimeTest(t, f)
	if initial := awaitOwnerServerHost(t, entered); initial.Err() != nil {
		t.Fatal(initial.Err())
	}
	s := f.server
	joinFirst := startOwnerResponderForTest(t, f, s, ctx, firstServer, firstWork, releaseAll)
	joinSecond := startOwnerResponderForTest(t, f, s, ctx, secondServer, secondWork, releaseAll)
	releaseInitial()
	for range 2 {
		select {
		case <-writing:
		case <-ctx.Done():
			t.Fatal("admitted initial waiters did not reach their writes")
		}
	}
	releaseFirst()
	assertOwnerFailureReply(t, first, failure)
	joinFirst()
	select {
	case <-done:
		t.Fatal("first delivery discarded another admitted writer")
	default:
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("entry closed while second reply owned it: %v", err)
	}
	releaseSecond()
	assertOwnerFailureReply(t, second, failure)
	if calls.Load() != 1 {
		t.Fatalf("admitted replay reran host: calls=%d", calls.Load())
	}
	joinSecond()
	if err := joinRuntime(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("runtime lost initial error: %v", err)
	}
}

func admitOwnerReplayForTest(t *testing.T, f *ownerServerFixture, ctx context.Context) (*net.UnixConn, *net.UnixConn, acceptedOwnerWork) {
	t.Helper()
	client := f.dial(t)
	if err := f.server.listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	server, err := f.server.listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	owner := f.server
	t.Cleanup(func() { owner.finishConnection(server) })
	if !owner.registerConnection(server) {
		t.Fatal("native replay registration refused")
	}
	request := f.requestContext(t, ctx, ownerframe.OwnerRecoverSaved)
	request.Source = f.entry.operation.Intent().Inputs.Initial.Source
	request.InitialResultFor = request.Owner
	if err = ownerframe.WriteOwnerFrame(client, request); err != nil {
		t.Fatal(err)
	}
	decoded, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(server))
	if err != nil {
		t.Fatal(err)
	}
	work, err := owner.acceptWork(ctx, server, decoded)
	if err != nil {
		t.Fatal(err)
	}
	return client, server, work
}

func startOwnerResponderForTest(t *testing.T, f *ownerServerFixture, s *ownerServer, ctx context.Context, connection *net.UnixConn, work acceptedOwnerWork, release func()) func() {
	t.Helper()
	done := make(chan struct{})
	var once sync.Once
	join := func() {
		once.Do(func() {
			select {
			case <-done:
			case <-time.After(hanglimit.Duration):
				f.retain = true
				t.Error("accepted replay responder did not join")
			}
		})
	}
	t.Cleanup(func() { release(); join() })
	go func() {
		defer close(done)
		defer s.finishConnection(connection)
		s.respondToWork(ctx, connection, work)
	}()
	return join
}

func TestOwnerFailedReplayWriteDoesNotConsumeTerminalDelivery(t *testing.T) {
	var calls, writes atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{}, io.ErrUnexpectedEOF
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	if _, err := f.server.prepareInitial(t.Context()); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	f.server.writeReply = func(connection *net.UnixConn, reply ownerframe.OwnerReply) error {
		if writes.Add(1) == 1 {
			data, err := controlrecord.MarshalCanonical(reply)
			if err != nil {
				return err
			}
			if _, err = connection.Write(data[:len(data)/2]); err != nil {
				return err
			}
			return io.ErrShortWrite
		}
		return ownerframe.WriteOwnerFrame(connection, reply)
	}
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	request := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial, InitialResultFor: owner}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reader := contextPassiveReader(t, f.entry.journal)
	outcome, err := infraclient.RequestBoundPreparation(ctx, reader, owner, request)
	if outcome != (infrapreparation.PreparationOutcome{}) || writes.Load() != 1 {
		t.Fatalf("failed write was automatically replayed: outcome=%v writes=%d err=%v", outcome, writes.Load(), err)
	}
	exchangefixture.RequireContactError(t, err)
	select {
	case <-f.server.result.Delivered():
		t.Fatal("partial frame consumed terminal handoff")
	default:
	}
	// This second request is an explicit non-Own replay decision by this caller.
	outcome, err = infraclient.RequestBoundPreparation(ctx, reader, owner, request)
	if err != nil || outcome.Condition != infradisposition.PreparationFault || calls.Load() != 1 || writes.Load() != 2 {
		t.Fatalf("explicit replay lost cached failure: outcome=%v calls=%d writes=%d err=%v", outcome, calls.Load(), writes.Load(), err)
	}
	select {
	case <-f.server.result.Delivered():
	default:
		t.Fatal("successful full frame did not consume terminal delivery")
	}
}

func assertOwnerFailureReply(t *testing.T, connection *net.UnixConn, failure infrapreparation.PreparationFailure) {
	t.Helper()
	reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(connection))
	if err != nil {
		t.Fatalf("admitted full frame was cut: %v", err)
	}
	if reply.Code != ownerframe.OwnerFault || reply.Failure != failure {
		t.Fatalf("cached initial failure reply lost: %v", reply)
	}
}
