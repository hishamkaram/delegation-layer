package infrastructure

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnerServerInitialPreparationKeepsOriginalDeadline(t *testing.T) {
	observed := make(chan time.Time, 1)
	var calls atomic.Int32
	host := &ownerServerTestHost{ensure: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		deadline, finite := ctx.Deadline()
		if !finite {
			t.Error("initial preparation has no finite deadline")
		}
		if calls.Add(1) == 1 {
			observed <- deadline
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	f := newOwnerServerFixture(t, host)
	server := f.server
	cancel, _, join := startRuntimeFixture(t, f)
	t.Cleanup(func() { cancel(); join() })
	select {
	case <-server.result.Done():
	case <-time.After(hanglimit.Duration):
		t.Fatal("initial preparation did not settle")
	}
	if server.result.Read().Cause != nil || server.result.Read().Outcome.Disposition.Kind != infradisposition.DispositionWarmReuse {
		t.Fatalf("initial preparation: %+v %v", server.result.Read().Outcome.Disposition, server.result.Read().Cause)
	}
	expected, err := infraprotocol.CanonicalStartupTime(f.entry.operation.Intent().Deadline)
	if err != nil {
		t.Fatal(err)
	}
	if deadline := <-observed; !deadline.Equal(expected) {
		t.Fatalf("initial deadline renewed: %v != %v", deadline, expected)
	}
	cancel()
	join()
	if calls.Load() != 1 {
		t.Fatalf("runtime initial preparation calls = %d, want 1", calls.Load())
	}
}

func TestOwnerServerRejectsSpoofedNativeClientAndPublication(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	f.start()
	for _, spoof := range []string{"client", "publication"} {
		request := f.request(t, ownerframe.OwnerEnsureOwn)
		if spoof == "client" {
			request.Client.PID++
		} else {
			request.PublicationSHA256 = strings.Repeat("f", 64)
		}
		connection := f.dial(t)
		if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
			t.Fatal(err)
		}
		if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerRefused {
			t.Fatalf("spoof %s accepted: %s", spoof, reply.Code)
		}
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("refusal closed entry: %v", err)
	}
}

func TestOwnerServerPreservesVerifiedStartedDispositionOnHostFault(t *testing.T) {
	host := &ownerServerTestHost{ensure: func(_ context.Context, _ Operation, selected infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		digest, err := selected.Digest()
		if err != nil {
			return infradisposition.Disposition{}, err
		}
		// Protocol component value only; this fake is not native Start proof.
		return infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: infralaunch.LaunchContextReference{SHA256: digest}}, os.ErrClosed
	}}
	f := newOwnerServerFixture(t, host)
	f.start()
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply := readServerReply(t, connection)
	if reply.Code != ownerframe.OwnerFault || reply.Disposition.Kind != infradisposition.DispositionStarted || reply.Disposition.Context != f.entry.operation.Intent().Inputs.Context {
		t.Fatalf("host fault erased known outcome: %+v", reply)
	}
}

func TestOwnerServerOperationCapacityReservesStatusAndReturnsExactBusy(t *testing.T) {
	entered := make(chan context.Context, workslots.OperationLimit)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	host := &ownerServerTestHost{ensure: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		entered <- ctx
		<-release
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	f := newOwnerServerFixture(t, host)
	t.Cleanup(unblock)
	f.start()
	connections := make([]*net.UnixConn, 0, workslots.OperationLimit)
	for range workslots.OperationLimit {
		connection := f.dial(t)
		if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
			t.Fatal(err)
		}
		awaitOwnerServerHost(t, entered)
		connections = append(connections, connection)
	}
	status := f.dial(t)
	statusRequest := f.request(t, ownerframe.OwnerStatus)
	if err := ownerframe.WriteOwnerFrame(status, statusRequest); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, status); reply.Code != ownerframe.OwnerOK {
		t.Fatalf("long operations starved Status: %s", reply.Code)
	}
	excess := f.dial(t)
	busyRequest := f.request(t, ownerframe.OwnerEnsureOwn)
	if err := ownerframe.WriteOwnerFrame(excess, busyRequest); err != nil {
		t.Fatal(err)
	}
	busy := readServerReply(t, excess)
	if busy.Code != ownerframe.OwnerBusy {
		t.Fatalf("operation cap did not give known Busy: %+v", busy)
	}
	if diagnostic := f.server.diagnostic(); diagnostic != nil {
		t.Fatalf("clean capacity refusal occupied diagnostic slot: %v", diagnostic)
	}
	intent, assumption, publication, _, err := f.server.readResident(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = peerauth.Reply(intent, assumption, publication, busyRequest, busy); err != nil {
		t.Fatalf("Busy changed subject: %v", err)
	}
	select {
	case <-entered:
		t.Fatal("over-cap operation invoked host")
	default:
	}
	unblock()
	for _, connection := range connections {
		if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerOK {
			t.Fatalf("accepted capacity work refused: %s", reply.Code)
		}
	}
}

func TestOwnerServerIncompleteNativeFrameHasFiniteDeadline(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	f.start()
	started := time.Now()
	connection := f.dial(t)
	var data [1]byte
	if _, err := connection.Read(data[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("incomplete frame not closed within socket watchdog: %v", err)
	}
	if elapsed := time.Since(started); elapsed < contactio.FrameReadTimeout {
		t.Fatalf("frame budget expired after %s, before its fixed duration %s", elapsed, contactio.FrameReadTimeout)
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("frame timeout closed resident: %v", err)
	}
}

func TestOwnerServerAcceptFaultRetainsAcceptedWorkAndEntry(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		entered <- ctx
		<-release
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	t.Cleanup(unblock)
	f.start()
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
		t.Fatal(err)
	}
	accepted := awaitOwnerServerHost(t, entered)
	if err := f.server.listener.SetDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-f.served:
		if err == nil {
			t.Fatal("unexpected accept fault was hidden")
		}
		f.served = nil
	case <-time.After(hanglimit.Duration):
		t.Fatal("accept loop did not return")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.server.stopAcceptAndDrain(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("active handler was treated as drained: %v", err)
	}
	if err := accepted.Err(); err != nil {
		t.Fatalf("accept failure canceled accepted operation: %v", err)
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("accept failure closed native owner: %v", err)
	}
	unblock()
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerOK {
		t.Fatalf("accepted work lost after accept fault: %s", reply.Code)
	}
}

func TestOwnerServerClosingRejectsAfterNativeValidationBeforeAdmission(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	client := f.dial(t)
	if err := f.server.listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	connection, err := f.server.listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.server.finishConnection(connection) })
	if !f.server.registerConnection(connection) {
		t.Fatal("fixture connection registration refused")
	}
	f.server.stopAccepting()
	if _, err = f.server.acceptWork(t.Context(), connection, request); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closing admitted validated native request: %v", err)
	}
	select {
	case <-f.server.drained:
		t.Fatal("drain ignored registered handler")
	default:
	}
	if err = client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerServerRejectsMissingSelectedContext(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	f.start()
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	request.Context = infralaunch.LaunchContextReference{SHA256: strings.Repeat("f", 64)}
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerRefused || calls.Load() != 0 {
		t.Fatalf("missing context dispatched: code=%s calls=%d", reply.Code, calls.Load())
	}
}

func TestOwnerServerNativeRootReplacementRefusesBeforeHostDispatch(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	f.start()
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	connection := f.dial(t)
	retained := f.root + "-retained"
	if err := os.Rename(f.root, retained); err != nil {
		t.Fatal(err)
	}
	// Restore the exact original directory before the fixture can drain and close
	// its borrowed entry. Never remove a nonempty or unidentified replacement.
	t.Cleanup(func() {
		if err := os.Remove(f.root); err != nil && !errors.Is(err, os.ErrNotExist) {
			f.retain = true
			t.Errorf("retain root replacement %s and %s: %v", f.root, retained, err)
			return
		}
		if err := os.Rename(retained, f.root); err != nil {
			f.retain = true
			t.Errorf("retain original root %s: %v", retained, err)
		}
	})
	if err := os.Mkdir(f.root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerRefused {
		t.Fatalf("root replacement accepted: %s", reply.Code)
	}
}

func TestOwnerReplayRefusesDifferentSubjectWithoutRepeatingHost(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var calls atomic.Int32
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infrabinding.SavedBindingSource, _ ResidentGuards, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		entered <- ctx
		<-release
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	join := startOwnerInitialTest(t, f, unblock)
	awaitOwnerServerHost(t, entered)
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	selection := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial, InitialResultFor: owner}
	selection.Operation.Source.OwnerID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	reader := contextPassiveReader(t, f.entry.journal)
	outcome, err := infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationRefused || calls.Load() != 1 {
		t.Fatalf("wrong subject consumed initial work: outcome=%v calls=%d err=%v", outcome, calls.Load(), err)
	}
	unblock()
	if err = join(); err != nil {
		t.Fatal(err)
	}
	selection.Operation = f.entry.operation.Intent().Inputs.Initial
	outcome, err = infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationOK || calls.Load() != 1 {
		t.Fatalf("matching replay repeated host or lost result: %v calls=%d err=%v", outcome, calls.Load(), err)
	}
}

func TestOwnerInitialFailureContextMismatchDoesNotConsumeResult(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{recoverSaved: func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{}, context.Canceled
	}}, ownerServerFixtureSelection{initial: infrastartup.InitialRecoverSaved})
	if _, err := f.server.prepareInitial(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	changed := f.birthContext(t)
	changed.ControlEnvironment = append(changed.ControlEnvironment, "FIXTURE_SELECTED_CONTEXT=other")
	reference, err := StageLaunchContext(t.Context(), f.entry.journal.store, changed)
	if err != nil {
		t.Fatal(err)
	}
	f.start()
	owner := f.request(t, ownerframe.OwnerStatus).Owner
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	selection := infrapreparation.PreparationRequest{Operation: f.entry.operation.Intent().Inputs.Initial, InitialResultFor: owner, Context: reference}
	reader := contextPassiveReader(t, f.entry.journal)
	outcome, err := infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationRefused {
		t.Fatalf("different context did not refuse: %v %v", outcome, err)
	}
	select {
	case <-f.server.result.Delivered():
		t.Fatal("wrong context consumed initial failure")
	default:
	}
	selection.Context = f.entry.operation.defaultContextReference()
	outcome, err = infraclient.RequestBoundPreparation(ctx, reader, owner, selection)
	if err != nil || outcome.Condition != infradisposition.PreparationFault || outcome.Failure.Causes&infrapreparation.PreparationCauseCanceled == 0 {
		t.Fatalf("matching cached failure lost: %v %v", outcome, err)
	}
}

func TestOwnerRequestAuthenticationPrecedesHost(t *testing.T) {
	var calls atomic.Int32
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	f.start()
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	request.Client.PID++
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerRefused || calls.Load() != 0 {
		t.Fatalf("unauthenticated request reached host: %v", reply)
	}
}

func TestOwnerEstablishmentReusesIndependentTarget(t *testing.T) {
	var calls atomic.Int32
	b := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	b.start()
	// Different accepted component data must not force an already serving B to
	// match A's installation. This does not claim native runner eligibility.
	different := b.entry.operation.Artifacts()
	different.Runner = filepath.Join(b.root, "another-installed-runner")
	a := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{artifacts: different})
	a.start()
	target, err := infraorigin.NewOrigin(b.root, b.entry.operation.Intent().Inputs.RootID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	established, err := infraclient.RequestOtherEstablishment(ctx, contextPassiveReader(t, a.entry.journal), a.request(t, ownerframe.OwnerStatus).Owner, target, b.entry.operation.defaultContextReference(), infrastartup.InitialOperation{})
	if err != nil || established.Owner != b.request(t, ownerframe.OwnerStatus).Owner || calls.Load() != 0 {
		t.Fatalf("A replaced or prepared serving B: owner=%v calls=%d err=%v", established, calls.Load(), err)
	}
	outcome, err := infraclient.RequestBoundPreparation(ctx, contextPassiveReader(t, b.entry.journal), established.Owner, infrapreparation.PreparationRequest{})
	if err != nil || outcome.Condition != infradisposition.PreparationOK || calls.Load() != 1 {
		t.Fatalf("B preparation did not run once: %v calls=%d err=%v", outcome, calls.Load(), err)
	}
}
