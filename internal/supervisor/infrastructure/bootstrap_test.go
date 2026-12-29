package infrastructure

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestReadyCurrentRequiresExactCompletedOperation(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	request := upgradeRequestFixture(t, f, infraupgrade.UpgradeReadyCurrent)
	if err := request.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("ReadyCurrent accepted absent A: %v", err)
	}
	request.Request.OperationID = infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32))
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	ready := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}}
	if err := infraupgrade.ValidateUpgradeOutcomeSubject(request.Request, ready); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("ReadyCurrent succeeded without completed A: %v", err)
	}
	// An owner can refuse before opening canonical A; that is never success.
	refused := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeRefused, Preflight: ready.Preflight, ReasonCode: "not_current"}
	if err := infraupgrade.ValidateUpgradeOutcomeSubject(request.Request, refused); err != nil {
		t.Fatal(err)
	}
}

func TestReadyCurrentReachesOnlyAuthenticatedUpgradeHost(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialUpgradePreflight})
	a := infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32))
	f.server.host = upgradeTestHost{EntryHost: f.server.host, execute: func(_ context.Context, _ Operation, _ infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, _ ResidentGuards, _ DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		calls.Add(1)
		if request.Action != infraupgrade.UpgradeReadyCurrent || request.OperationID != a {
			t.Error("ReadyCurrent lost exact action/A")
		}
		return infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeRefused, ReasonCode: "not_current"}, nil
	}}
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	request := upgradeRequestFixture(t, f, infraupgrade.UpgradeReadyCurrent)
	request.Request.OperationID = a
	reply := readUpgradeReply(t, f, request)
	if reply.Outcome.Condition != infraupgrade.UpgradeRefused || calls.Load() != 1 {
		t.Fatalf("ReadyCurrent did not reach checked owner: %+v calls=%d", reply, calls.Load())
	}
	request.Request.Action = "unknown-readiness"
	if err := request.Validate(); !errors.Is(err, infraorigin.ErrIdentity) || calls.Load() != 1 {
		t.Fatalf("unknown action acquired authority: %v", err)
	}
}

func TestReadyCurrentUnsupportedOwnerHasNoOrdinaryFallback(t *testing.T) {
	var ordinary atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		ordinary.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialUpgradePreflight})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	reader := contextPassiveReader(t, f.entry.journal)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	request := upgradeRequestFixture(t, f, infraupgrade.UpgradeReadyCurrent)
	request.Request.OperationID = infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32))
	outcome, err := infraclient.RequestBoundUpgrade(ctx, reader, request.Owner, request.Request)
	if !errors.Is(err, infraprotocol.ErrOwnerIncompatible) || outcome.Condition != infraupgrade.UpgradeUnsupported || ordinary.Load() != 0 {
		t.Fatalf("unsupported ReadyCurrent fell back: outcome=%+v ordinary=%d err=%v", outcome, ordinary.Load(), err)
	}
}

func TestUpgradeStopWhileOperationWaitsForBootstrapIsBusyThenProgresses(t *testing.T) {
	host := &ownerServerTestHost{}
	f := newOwnerServerFixture(t, host)
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	entered, progressed := make(chan struct{}), make(chan struct{})
	host.ensure = func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		close(entered)
		err := pueue.WithExistingBootstrapLockContext(ctx, f.root, func(context.Context) error {
			close(progressed)
			return nil
		})
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, err
	}
	reader := contextPassiveReader(t, f.entry.journal)
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	request.Context = f.entry.operation.defaultContextReference()
	selected := request.Owner
	f.start()
	connection := f.dial(t)
	err := pueue.WithBootstrapLockContext(ctx, f.root, func(context.Context) error {
		if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
			return err
		}
		select {
		case <-entered:
		case <-ctx.Done():
			return ctx.Err()
		}
		result, err := shutdown.StopOwnerServingAt(ctx, reader, selected)
		if err != nil || result.State != ownerstatus.OwnerStopBusy || result.Startup != selected || f.server.isClosing() {
			t.Errorf("admitted bootstrap waiter did not refuse serving release: %+v %v", result, err)
		}
		select {
		case <-progressed:
			t.Error("operation crossed the held bootstrap fence")
		default:
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != ownerframe.OwnerOK || reply.Disposition.Kind != infradisposition.DispositionWarmReuse {
		t.Fatalf("operation did not progress after fence unlock: %+v", reply)
	}
	select {
	case <-progressed:
	default:
		t.Fatal("successful reply preceded bootstrap progress")
	}
}

func TestUpgradeStopReleasesServingUnderBootstrapBeforeActualChildWait(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Reuse the existing finite native component child and its sole cmd.Wait.
	// This proves serving versus Wait ownership, not Pueue daemon placement.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	child, attempt := newUpgradeWaitChild(t)
	if err := f.server.waits.RegisterDaemonWait(f.root, child.command.Process.Pid, attempt.NativeCompletion()); err != nil {
		t.Fatal(err)
	}
	reader := contextPassiveReader(t, f.entry.journal)
	selected, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	joinUpgradeServingRelease(t, f, ctx)
	f.start()
	err = pueue.WithBootstrapLockContext(ctx, f.root, func(context.Context) error {
		result, stopErr := shutdown.StopOwnerServingAt(ctx, reader, selected)
		if stopErr != nil || result.State != ownerstatus.OwnerServingReleased || result.ProcessClosure != ownerstatus.OwnerProcessPending || result.Startup != selected {
			t.Errorf("serving release acquired bootstrap or claimed process closure: %+v %v", result, stopErr)
		}
		select {
		case <-attempt.NativeCompletion():
			t.Error("serving release ended the owned child before its input closed")
		default:
		}
		f.server.waits.mu.Lock()
		registration, retained := f.server.waits.active[attempt.NativeCompletion()]
		f.server.waits.mu.Unlock()
		if !retained || registration.pid != child.command.Process.Pid {
			t.Error("serving release discarded the actual child Wait")
		}
		return stopErr
	})
	if err != nil {
		t.Fatal(err)
	}
	finishUpgradeWaitChild(t, ctx, child, attempt)
}

func newUpgradeWaitChild(t *testing.T) (*producerNativeFixture, *StartupAttempt) {
	t.Helper()
	child := newProducerNativeFixture(t)
	attempt, err := producerInvocation(t).establishOutside(t.Context(), child.store, child.request, child.host, child.native(t, nil))
	if attempt != nil {
		child.attempts = append(child.attempts, attempt)
	}
	if err != nil || attempt == nil || attempt.NativeCompletion() == nil {
		t.Fatalf("finite native child establishment: %v", err)
	}
	child.ready(t, attempt)
	return child, attempt
}

func finishUpgradeWaitChild(t *testing.T, ctx context.Context, child *producerNativeFixture, attempt *StartupAttempt) {
	t.Helper()
	if err := child.stop.Close(); err != nil {
		t.Fatal(err)
	}
	child.stop = nil
	select {
	case <-attempt.NativeCompletion():
		if waitErr, complete := attempt.NativeWaitError(); !complete || waitErr != nil {
			t.Fatalf("actual child Wait: complete=%t err=%v", complete, waitErr)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func joinUpgradeServingRelease(t *testing.T, f *ownerServerFixture, ctx context.Context) {
	t.Helper()
	released := make(chan error, 1)
	ctx, cancel := context.WithCancel(ctx)
	t.Cleanup(func() {
		cancel()
		if err := <-released; err != nil {
			t.Error(err)
			return
		}
		if err := f.server.fault(); err != nil {
			t.Error(err)
			return
		}
		// The actual server is drained and its endpoint/lease are released.
		// The fixture's separate served channel still joins its serving loop.
		f.server = nil
	})
	go func() {
		select {
		case <-f.server.drained:
			_, err := f.entry.releaseServingContext(ctx)
			released <- err
		case <-ctx.Done():
			released <- ctx.Err()
		}
	}()
}
