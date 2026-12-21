package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartfixture"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// historicalPendingTestError carries the infrastructure owner's historical
// pending tag without supplying any classified cause of its own.
type historicalPendingTestError struct{}

func (historicalPendingTestError) Error() string                { return "historical resident remains live" }
func (historicalPendingTestError) HistoricalDaemonWaitPending() {}

// qualifiedRestartTestWaitOwner models #215: the actual Start/Wait handle is
// registered (the test process owns it), but direct custody is reported
// unavailable as if the Wait were stranded in a released predecessor.
type qualifiedRestartTestWaitOwner struct {
	*runtimeRestartTestWaitOwner
	custody       error
	closure       func(context.Context) error
	closureCalls  int
	daemonPresent []bool
}

func (owner *qualifiedRestartTestWaitOwner) RequireRuntimeRestartCustody(context.Context, string, processidentity.ProcessRef) (bool, error) {
	return owner.custody == nil, owner.custody
}

func (owner *qualifiedRestartTestWaitOwner) RequireRuntimeRestartHistoricalClosure(ctx context.Context, _ string) error {
	owner.closureCalls++
	birth, ready, err := owner.Birth(0)()
	if err != nil || !ready {
		return errors.Join(protocol.ErrUnknown, err)
	}
	present, err := processwatch.ProcessPresent(birth)
	if err != nil {
		return err
	}
	owner.daemonPresent = append(owner.daemonPresent, present)
	return owner.closure(ctx)
}

func qualifiedRuntimeRestartNativeFixture(t *testing.T, closure func(context.Context) error) (nativePrivateSupervisorFixture, *Client, *qualifiedRestartTestWaitOwner, restartstate.RuntimeRestartReference) {
	t.Helper()
	fixture, client, base, from := runtimeRestartNativeFixture(t)
	owner := &qualifiedRestartTestWaitOwner{runtimeRestartTestWaitOwner: base, closure: closure}
	client.options.DaemonWaitOwner = owner
	return fixture, client, owner, from
}

func TestPrivateSupervisorNativeQualifiedRestartWaitsForHistoricalClosure(t *testing.T) {
	pending := 2
	fixture, client, owner, from := qualifiedRuntimeRestartNativeFixture(t, func(context.Context) error {
		if pending > 0 {
			pending--
			return errors.Join(historicalPendingTestError{}, historicalPendingTestError{})
		}
		return nil
	})
	runtimeRestartNativeQuiesce(t, fixture.stateRoot, client, from)
	if !joinDaemonWait(t, owner.Done(0)) {
		return
	}
	record, found, err := bootstraprecord.Read(fixture.stateRoot)
	if err != nil || !found || record.RuntimeRestart == nil || !record.RuntimeRestart.HistoricalClosureRequired || record.RuntimeRestart.Phase != restartstate.RuntimeRestartDaemonClosed {
		t.Fatalf("qualified acceptance lost its closure marker: %+v found=%t err=%v", record.RuntimeRestart, found, err)
	}
	if owner.closureCalls != 3 {
		t.Fatalf("historical closure was not re-observed until proven: calls=%d", owner.closureCalls)
	}
	for _, present := range owner.daemonPresent {
		if present {
			t.Fatal("historical closure was checked before the old daemon was absent")
		}
	}
}

// A live historical resident blocks daemon_closed and therefore any successor
// Start; once it exits, the same operation completes with exactly one Start.
func TestPrivateSupervisorNativeQualifiedRestartStuckHistoricalOwnerStaysPending(t *testing.T) {
	live := true
	fixture, client, owner, from := qualifiedRuntimeRestartNativeFixture(t, func(context.Context) error {
		if live {
			return historicalPendingTestError{}
		}
		return nil
	})
	err := WithExistingBootstrapLockContext(restartfixture.Context(t), fixture.stateRoot, func(ctx context.Context) error {
		_, err := client.QuiesceForRuntimeRestart(ctx, fixture.stateRoot, from)
		return err
	})
	assertHistoricalOwnerPending(t, err, nil)
	assertMarkedRestartNotClosed(t, fixture.stateRoot)
	if !joinDaemonWait(t, owner.Done(0)) {
		return
	}
	successor := runtimeRestartTestReference(t, fixture.stateRoot, 2)
	startCalls, closureAtStart := 0, 0
	client.options.DaemonStartGuard = daemonStartGuardFunc(func(_ context.Context, _ string, start func() error) error {
		startCalls++
		closureAtStart = owner.closureCalls
		return start()
	})
	startSuccessor := func() (restartstate.PrivateRuntimeRestartObservation, error) {
		return startQualifiedRuntimeRestartSuccessor(t, fixture.stateRoot, client, from, successor)
	}
	if _, err = startSuccessor(); err == nil || startCalls != 0 {
		t.Fatalf("successor started while a historical resident was live: calls=%d err=%v", startCalls, err)
	}
	live = false
	view := runtimeRestartNativeQuiesce(t, fixture.stateRoot, client, from)
	if view.Phase != restartstate.RuntimeRestartDaemonClosed {
		t.Fatalf("closed history did not complete quiescence: %+v", view)
	}
	completed, err := startSuccessor()
	if err != nil || completed.Phase != restartstate.RuntimeRestartReady || startCalls != 1 || closureAtStart == 0 {
		t.Fatalf("successor after historical closure: view=%+v calls=%d closure=%d err=%v", completed, startCalls, closureAtStart, err)
	}
	if owner.Count() != 2 {
		t.Fatalf("successor Start was not registered exactly once: %d", owner.Count())
	}
}

func assertMarkedRestartNotClosed(t *testing.T, root string) {
	t.Helper()
	record, found, err := bootstraprecord.Read(root)
	if err != nil || !found || record.RuntimeRestart == nil || record.RuntimeRestart.Phase == restartstate.RuntimeRestartDaemonClosed || !record.RuntimeRestart.HistoricalClosureRequired {
		t.Fatalf("stuck historical owner advanced to daemon_closed: %+v err=%v", record.RuntimeRestart, err)
	}
}

func startQualifiedRuntimeRestartSuccessor(t *testing.T, root string, client *Client, from, successor restartstate.RuntimeRestartReference) (restartstate.PrivateRuntimeRestartObservation, error) {
	t.Helper()
	var view restartstate.PrivateRuntimeRestartObservation
	err := WithExistingBootstrapLockContext(restartfixture.Context(t), root, func(ctx context.Context) error {
		prepared, prepareErr := PrepareRuntimeRestartWithLock(ctx, root, from, client.options)
		if prepareErr != nil {
			return prepareErr
		}
		var startErr error
		view, startErr = prepared.StartRuntimeRestartSuccessor(ctx, root, from, successor)
		return errors.Join(startErr, prepared.Close())
	})
	return view, err
}

// Production shape: the operation context ends while the owner is observing,
// so the owner returns its tagged pending joined with that context's error.
// Both production shapes of an observation cut short by the operation context:
// the traversal's own tagged pending joined with that context's error, and a
// history read whose interruption the owner reported as an evidence fault.
func TestPrivateSupervisorNativeQualifiedRestartInterruptedObservationStaysPending(t *testing.T) {
	for name, interrupted := range map[string]func(context.Context) error{
		"traversal": func(observed context.Context) error {
			return errors.Join(historicalPendingTestError{}, observed.Err())
		},
		"history read": func(observed context.Context) error {
			return errors.Join(historicalPendingTestError{}, errors.Join(task.ErrEvidenceFault, observed.Err()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(restartfixture.Context(t))
			defer cancel()
			fixture, client, owner, from := qualifiedRuntimeRestartNativeFixture(t, func(observed context.Context) error {
				cancel()
				return interrupted(observed)
			})
			err := WithExistingBootstrapLockContext(ctx, fixture.stateRoot, func(ctx context.Context) error {
				_, err := client.QuiesceForRuntimeRestart(ctx, fixture.stateRoot, from)
				return err
			})
			assertHistoricalOwnerPending(t, err, context.Canceled)
			if owner.closureCalls != 1 {
				t.Fatalf("interrupted observation was retried: %d", owner.closureCalls)
			}
			assertMarkedRestartNotClosed(t, fixture.stateRoot)
			joinDaemonWait(t, owner.Done(0))
		})
	}
}

func assertHistoricalOwnerPending(t *testing.T, err, interrupted error) {
	t.Helper()
	var failure *restartstate.PrivateRuntimeRestartError
	if !errors.As(err, &failure) || failure.ReasonCode != "historical_owner_pending" || !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("historical owner was not a mapped pending restart: %v", err)
	}
	if interrupted != nil && !errors.Is(err, interrupted) {
		t.Fatalf("ended operation context was hidden: %v", err)
	}
	if restartstate.HistoricalWaitPendingOnly(errors.Unwrap(failure)) || !errors.As(failure.DiagnosticCause(), new(historicalPendingTestError)) {
		t.Fatalf("historical tag leaked into classified causes or was lost from diagnostics: %v / %v", failure, failure.DiagnosticCause())
	}
}

// A pure custody refusal at capture is typed and accepts nothing.
func TestPrivateSupervisorNativeRestartCustodyRefusalAcceptsNothing(t *testing.T) {
	refusal := errors.New("fixture custody unavailable")
	fixture, client, owner, from := qualifiedRuntimeRestartNativeFixture(t, func(context.Context) error { return nil })
	owner.custody = refusal
	err := WithExistingBootstrapLockContext(restartfixture.Context(t), fixture.stateRoot, func(ctx context.Context) error {
		_, err := client.QuiesceForRuntimeRestart(ctx, fixture.stateRoot, from)
		return err
	})
	var failure *restartstate.PrivateRuntimeRestartError
	if !errors.As(err, &failure) || failure.ReasonCode != "runtime_restart_custody_unavailable" || !errors.Is(err, refusal) || errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) {
		t.Fatalf("custody refusal was not typed: %v", err)
	}
	if _, found, readErr := bootstraprecord.Read(fixture.stateRoot); readErr != nil || found {
		t.Fatalf("custody refusal accepted a journal: found=%t err=%v", found, readErr)
	}
	if err = client.Ready(t.Context()); err != nil || owner.closureCalls != 0 {
		t.Fatalf("custody refusal touched the daemon: calls=%d err=%v", owner.closureCalls, err)
	}
}

// Qualified custody names no Wait handle, so the endpoint peer is the only
// identity proof: another incarnation, even a live one, is refused.
func TestPrivateSupervisorNativeRestartPeerProofRequiresExactDaemon(t *testing.T) {
	_, client, owner, _ := runtimeRestartNativeFixture(t)
	daemon, err := awaitDaemonBirth(t, owner.Birth(0))
	if err != nil {
		t.Fatal(err)
	}
	if err = client.requireRuntimeRestartPeer(t.Context(), daemon); err != nil {
		t.Fatalf("exact daemon peer refused: %v", err)
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err = client.requireRuntimeRestartPeer(t.Context(), self); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("another incarnation passed peer proof: %v", err)
	}
}

func TestPrivateSupervisorNativeQualifiedRestartFaultIsNotPending(t *testing.T) {
	fault := errors.New("history evidence fault")
	fixture, client, owner, from := qualifiedRuntimeRestartNativeFixture(t, func(context.Context) error {
		return errors.Join(historicalPendingTestError{}, fault)
	})
	err := WithExistingBootstrapLockContext(restartfixture.Context(t), fixture.stateRoot, func(ctx context.Context) error {
		_, err := client.QuiesceForRuntimeRestart(ctx, fixture.stateRoot, from)
		return err
	})
	if !errors.Is(err, fault) || errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) || owner.closureCalls != 1 {
		t.Fatalf("joined history fault became pending or was retried: calls=%d err=%v", owner.closureCalls, err)
	}
	joinDaemonWait(t, owner.Done(0))
}

func TestHistoricalWaitPendingOnlyRequiresEveryBranchTagged(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"tagged", historicalPendingTestError{}, true},
		{"joined tagged", errors.Join(historicalPendingTestError{}, historicalPendingTestError{}), true},
		{"joined fault", errors.Join(historicalPendingTestError{}, protocol.ErrBinding), false},
		{"untagged", protocol.ErrBinding, false},
		{"nil", nil, false},
		{"deadline", errors.Join(historicalPendingTestError{}, context.DeadlineExceeded), false},
	} {
		if got := restartstate.HistoricalWaitPendingOnly(test.err); got != test.want {
			t.Errorf("%s: got %t want %t", test.name, got, test.want)
		}
	}
}

// legacyRuntimeRestartRecord is the released 0.11.1 record shape. A reader of
// that shape must refuse a marked record, so it can never resume a qualified
// restart without enforcing historical closure; unmarked records are unchanged.
type legacyRuntimeRestartRecord struct {
	From              restartstate.RuntimeRestartReference `json:"from"`
	Binding           supervisorref.SupervisorRef          `json:"binding"`
	Phase             restartstate.RuntimeRestartPhase     `json:"phase"`
	OldPID            int                                  `json:"old_pid"`
	OldProcessStart   string                               `json:"old_process_start"`
	Successor         restartstate.RuntimeRestartReference `json:"successor,omitempty"`
	NewPID            int                                  `json:"new_pid,omitempty"`
	NewProcessStart   string                               `json:"new_process_start,omitempty"`
	RetiredSuccessors []restartrecord.Retirement           `json:"retired_successors,omitempty"`
}

func TestRuntimeRestartClosureMarkerIsRefusedByLegacyReaders(t *testing.T) {
	record := restartrecord.Record{From: "from-token", Phase: restartstate.RuntimeRestartShutdownPending, OldPID: 17, OldProcessStart: "start"}
	legacy, err := bootstraprecord.MarshalRuntimeRestart(record)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		SchemaVersion  int                         `json:"schema_version"`
		RuntimeRestart *legacyRuntimeRestartRecord `json:"runtime_restart"`
	}
	if err = controlrecord.DecodeStrict(legacy, &old); err != nil || bytes.Contains(legacy, []byte("historical_closure_required")) {
		t.Fatalf("unmarked record changed for legacy readers: %s err=%v", legacy, err)
	}
	record.HistoricalClosureRequired = true
	marked, err := bootstraprecord.MarshalRuntimeRestart(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = controlrecord.DecodeStrict(marked, &old); err == nil {
		t.Fatal("legacy reader accepted a record that requires historical closure")
	}
	var current bootstraprecord.Record
	if err = controlrecord.DecodeStrict(marked, &current); err != nil || current.RuntimeRestart == nil || !current.RuntimeRestart.HistoricalClosureRequired {
		t.Fatalf("current reader lost the closure marker: %+v err=%v", current.RuntimeRestart, err)
	}
}
