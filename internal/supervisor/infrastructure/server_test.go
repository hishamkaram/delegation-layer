package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// The same-process component fixture skips managed-image/native-birth admission.
// It uses canonical journals, actual self observations and native Unix peers;
// it proves serving ownership, not a separately established resident/product.
type ownerServerFixture struct {
	root                 string
	entry                *ownedResidentEntry
	server               *ownerServer
	served               chan error
	retain               bool
	expectedCleanupFault error
}

type ownerServerTestHost struct {
	componentEntryHost
	ensure       func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error)
	continuation func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error)
	recoverSaved func(context.Context, Operation, infralaunch.LaunchContext, infrabinding.SavedBindingSource, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, error)
	manual       func(context.Context, Operation, infralaunch.LaunchContext, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error)
	restart      func(context.Context, Operation, infralaunch.LaunchContext, infrastartup.StartupReference, ResidentGuards, DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error)
	classify     func(error) infrapreparation.PreparationFailure
	establish    func(context.Context, *taskdir.Store, infrastartup.InitialOperation) error
	preflight    func(context.Context, Operation, infralaunch.LaunchContext, DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error)
}

func (h *ownerServerTestHost) ObserveRuntimeRestartCustody(ctx context.Context, op Operation, selected infralaunch.LaunchContext, wait DaemonWaitOwner) (infrarestart.RuntimeRestartCustody, error) {
	if h.preflight != nil {
		return h.preflight(ctx, op, selected, wait)
	}
	return h.componentEntryHost.ObserveRuntimeRestartCustody(ctx, op, selected, wait)
}

func (h *ownerServerTestHost) PrepareRuntimeRestart(ctx context.Context, op Operation, selected infralaunch.LaunchContext, from infrastartup.StartupReference, guards ResidentGuards, waits DaemonWaitOwner) (infradisposition.Disposition, infrarestart.RuntimeRestartReport, error) {
	if h.restart != nil {
		return h.restart(ctx, op, selected, from, guards, waits)
	}
	return h.componentEntryHost.PrepareRuntimeRestart(ctx, op, selected, from, guards, waits)
}

func (h *ownerServerTestHost) ValidateEstablishment(ctx context.Context, store *taskdir.Store, initial infrastartup.InitialOperation) error {
	if h.establish != nil {
		return h.establish(ctx, store, initial)
	}
	return h.componentEntryHost.ValidateEstablishment(ctx, store, initial)
}

func (h *ownerServerTestHost) EnsureOwnRoot(ctx context.Context, operation Operation, selected infralaunch.LaunchContext, guard ResidentGuards, waits DaemonWaitOwner) (infradisposition.Disposition, error) {
	if h.ensure == nil {
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}
	return h.ensure(ctx, operation, selected, guard, waits)
}

func (h *ownerServerTestHost) RecoverSaved(ctx context.Context, operation Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards ResidentGuards, waits DaemonWaitOwner) (infradisposition.Disposition, error) {
	if h.recoverSaved == nil {
		return h.componentEntryHost.RecoverSaved(ctx, operation, selected, source, guards, waits)
	}
	return h.recoverSaved(ctx, operation, selected, source, guards, waits)
}

func (h *ownerServerTestHost) PrepareContinuation(ctx context.Context, operation Operation, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource, guards ResidentGuards, waits DaemonWaitOwner) (infradisposition.Disposition, error) {
	if h.continuation == nil {
		return h.componentEntryHost.PrepareContinuation(ctx, operation, selected, source, guards, waits)
	}
	return h.continuation(ctx, operation, selected, source, guards, waits)
}

func (h *ownerServerTestHost) MigrateOwnRoot(ctx context.Context, op Operation, selected infralaunch.LaunchContext, guards ResidentGuards, waits DaemonWaitOwner) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	if h.manual != nil {
		return h.manual(ctx, op, selected, guards, waits)
	}
	return h.componentEntryHost.MigrateOwnRoot(ctx, op, selected, guards, waits)
}

func (h *ownerServerTestHost) ClassifyPreparation(err error) infrapreparation.PreparationFailure {
	if h.classify != nil {
		return h.classify(err)
	}
	return h.componentEntryHost.ClassifyPreparation(err)
}

type ownerServerFixtureSelection struct {
	// parent holds the fixture root. Empty selects the shared short parent.
	parent    string
	initial   infrastartup.InitialOperationKind
	deadline  time.Time
	artifacts infrastartup.Artifacts
}

func newOwnerServerFixture(t *testing.T, host *ownerServerTestHost) *ownerServerFixture {
	t.Helper()
	return newOwnerServerFixtureWithSelection(t, host, ownerServerFixtureSelection{})
}

func newOwnerServerRoot(t *testing.T, parent, prefix string) *ownerServerFixture {
	t.Helper()
	if parent == "" {
		var err error
		if parent, err = socketfixture.Parent(); err != nil {
			t.Fatal(err)
		}
	}
	directory, err := socketfixture.AcquireAt(parent, prefix)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &ownerServerFixture{root: directory.Path(), entry: &ownedResidentEntry{}}
	t.Cleanup(func() {
		if finishErr := directory.Finish(fixture.cleanup(t)); finishErr != nil {
			t.Error(finishErr)
		}
	})
	return fixture
}

func newOwnerServerFixtureWithSelection(t *testing.T, host *ownerServerTestHost, selection ownerServerFixtureSelection) *ownerServerFixture {
	t.Helper()
	fixture := newOwnerServerRoot(t, selection.parent, ".os-")
	root := fixture.root
	entry := fixture.entry
	var err error
	entry.store, err = taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	entry.journal, err = openIntentJournal(t.Context(), entry.store, true)
	if err != nil {
		t.Fatal(err)
	}
	var acquired bool
	entry.lease, acquired, err = entry.journal.tryAcquire(t.Context())
	if err != nil || !acquired {
		t.Fatalf("fixture lease: acquired=%v err=%v", acquired, err)
	}
	selected := contextForJournal(t, entry.journal)
	selected.OS = runtime.GOOS
	selected.ControlEnvironment = append(selected.ControlEnvironment, "OWNER_SERVER_FIXTURE_CONTEXT=selected")
	reference, _, err := entry.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	intent := ownerServerIntentFixture(t, entry.journal, entry.lease, reference, selection)
	requireJournalPut(t, entry.journal, entry.lease, intent)
	entry.operation, err = newRootOwnerOperation(intent, selected)
	if err != nil {
		t.Fatal(err)
	}
	startup, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err = entry.assumeAndPublish(t.Context(), startup); err != nil {
		t.Fatal(err)
	}
	fixture.server, err = newOwnerServer(t.Context(), entry, host)
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *ownerServerFixture) birthContext(t *testing.T) infralaunch.LaunchContext {
	t.Helper()
	selected, err := f.entry.journal.readContext(t.Context(), f.entry.operation.defaultContextReference())
	if err != nil {
		t.Fatalf("read fixture birth context: %v", err)
	}
	return selected
}

func ownerServerIntentFixture(t *testing.T, journal *intentJournal, lease *Lease, reference infralaunch.LaunchContextReference, selection ownerServerFixtureSelection) infrastartup.StartupIntent {
	t.Helper()
	intent := liveJournalIntent(t, journal)
	intent.Inputs.Initial = wirefixture.InitialOperation(journal.pin.RootID(), selection.initial)
	if selection.initial == infrastartup.InitialUpgradePreflight {
		intent.Inputs.RuntimeProducer = infrastartup.ProducerOutside
	}
	if selection.initial == infrastartup.InitialRuntimeRestart {
		previous := journalIntent(t, journal, 1)
		requireJournalPut(t, journal, lease, previous)
		from, err := infrastartup.ReferenceStartup(previous)
		if err != nil {
			t.Fatal(err)
		}
		intent.Sequence = 2
		intent.Epoch = "fedcba9876543210fedcba9876543210"
		intent.Inputs.Initial.RestartFrom = from
		intent.Inputs.RuntimeProducer = infrastartup.ProducerOutside
	}
	if selection.artifacts != (infrastartup.Artifacts{}) {
		intent.Inputs.Artifacts = selection.artifacts
	}
	if intent.Inputs.Initial != (infrastartup.InitialOperation{}) {
		intent.Protocol = infraprotocol.RecordProtocolVersion
	}
	if !selection.deadline.IsZero() {
		intent.Deadline = selection.deadline.UTC().Format(time.RFC3339Nano)
	}
	intent.Inputs.Context = reference
	startupfixture.RefreshIntentDigest(t, &intent)
	return intent
}

func (f *ownerServerFixture) cleanup(t *testing.T) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if f.server != nil {
		err := f.server.stopAcceptAndDrain(ctx)
		select {
		case <-f.server.drained:
			if err != nil && !errors.Is(err, f.expectedCleanupFault) {
				t.Errorf("retained server cleanup fault at %s: %v", f.root, err)
				return false
			}
			if diagnostic := f.server.diagnostic(); diagnostic != nil {
				t.Logf("bounded request diagnostic: %v", diagnostic)
			}
		default:
			t.Errorf("retained undrained server fixture %s: %v", f.root, err)
			return false
		}
	}
	if f.served != nil {
		select {
		case err := <-f.served:
			if err != nil {
				t.Logf("serving diagnostic: %v", err)
			}
		case <-ctx.Done():
			t.Errorf("retained serving fixture %s: %v", f.root, ctx.Err())
			return false
		}
	}
	if f.retain {
		t.Errorf("retained unresolved server fixture %s", f.root)
		return false
	}
	if err := f.entry.closeContext(ctx); err != nil {
		t.Errorf("retained resident fixture %s: %v", f.root, err)
		return false
	}
	return true
}

func (f *ownerServerFixture) start() { f.startContext(context.Background()) }

func (f *ownerServerFixture) startContext(ctx context.Context) {
	f.served = make(chan error, 1)
	go func() { f.served <- f.server.serve(ctx) }()
}

func (f *ownerServerFixture) request(t *testing.T, action ownerframe.OwnerAction) ownerframe.OwnerRequest {
	t.Helper()
	return f.requestContext(t, t.Context(), action)
}

func (f *ownerServerFixture) requestContext(t *testing.T, ctx context.Context, action ownerframe.OwnerAction) ownerframe.OwnerRequest {
	t.Helper()
	intent, assumption, publication, _, err := f.server.readResident(ctx)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := publication.Digest(intent, assumption)
	if err != nil {
		t.Fatal(err)
	}
	return ownerframe.OwnerRequest{Protocol: ownerwire.Protocol, RootID: intent.Inputs.RootID, Owner: assumption.Startup, PublicationSHA256: digest, Client: assumption.Process, Action: action, Deadline: time.Now().Add(10 * time.Second).UTC().Format(time.RFC3339Nano)}
}

func (f *ownerServerFixture) dial(t *testing.T) *net.UnixConn {
	t.Helper()
	connection, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: f.entry.endpoint.Identity().Path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := connection.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Error(closeErr)
		}
	})
	if err = connection.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	return connection
}

func readServerReply(t *testing.T, connection *net.UnixConn) ownerframe.OwnerReply {
	t.Helper()
	reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(connection))
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestOwnerServerStatusAndEnsureUseActualPublicationAndSelectedContext(t *testing.T) {
	var calls atomic.Int32
	host := &ownerServerTestHost{ensure: func(_ context.Context, _ Operation, selected infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		calls.Add(1)
		if selected.ControlEnvironment[0] != "PATH=/selected/bin" {
			t.Error("accepted selected context was not resolved")
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	f := newOwnerServerFixture(t, host)
	selected := contextForJournal(t, f.entry.journal)
	selected.OS = runtime.GOOS
	selected.ControlEnvironment = []string{"PATH=/selected/bin"}
	reference, _, err := f.entry.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	f.start()
	for _, action := range []ownerframe.OwnerAction{ownerframe.OwnerStatus, ownerframe.OwnerEnsureOwn} {
		request := f.request(t, action)
		if action == ownerframe.OwnerEnsureOwn {
			request.Context = reference
		}
		connection := f.dial(t)
		if err = ownerframe.WriteOwnerFrame(connection, request); err != nil {
			t.Fatal(err)
		}
		reply := readServerReply(t, connection)
		intent, assumption, publication, _, err := f.server.readResident(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err = peerauth.Reply(intent, assumption, publication, request, reply); err != nil {
			t.Fatal(err)
		}
		if reply.Code != ownerframe.OwnerOK || reply.Context != request.Context {
			t.Fatalf("wrong operation reply: %+v", reply)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("host calls=%d", calls.Load())
	}
}

func TestOwnerServerDisconnectDoesNotCancelAcceptedWorkAndDrainPreservesRegistration(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	host := &ownerServerTestHost{ensure: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, waits DaemonWaitOwner) (infradisposition.Disposition, error) {
		entered <- ctx
		<-release
		done := make(chan struct{})
		close(done)
		if err := waits.RegisterDaemonWait("", 1, done); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Errorf("foreign root wait accepted: %v", err)
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}}
	f := newOwnerServerFixture(t, host)
	t.Cleanup(unblock)
	serveContext, stopServing := context.WithCancel(t.Context())
	defer stopServing()
	f.startContext(serveContext)
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	ctx := awaitOwnerServerHost(t, entered)
	deadline, finite := ctx.Deadline()
	expected, err := infraprotocol.CanonicalStartupTime(request.Deadline)
	if err != nil || !finite || !deadline.Equal(expected) {
		t.Fatalf("accepted deadline changed: %v %v", deadline, err)
	}
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	stopServing()
	f.server.stopAccepting()
	if err := ctx.Err(); err != nil {
		t.Fatalf("disconnect/stop canceled accepted work: %v", err)
	}
	select {
	case <-f.server.drained:
		t.Fatal("drain completed while host owns work")
	default:
	}
	done := make(chan struct{})
	close(done)
	if err := f.server.waits.RegisterDaemonWait(f.root, 1, done); err != nil {
		t.Fatalf("Wait registration closed before host drain: %v", err)
	}
	unblock()
	drainCtx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := f.server.stopAcceptAndDrain(drainCtx); err != nil {
		t.Fatalf("ordinary disconnect poisoned clean drain: %v", err)
	}
	if f.server.diagnostic() == nil {
		t.Fatal("disconnect diagnostic was lost")
	}
	select {
	case <-f.server.drained:
	default:
		t.Fatal("handlers not drained")
	}
	// Callback drain does not join the canonical worker retained by the host.
	// Resident cleanup owns the later registration boundary.
	if err := f.server.waits.RegisterDaemonWait(f.root, 1, done); err != nil {
		t.Fatalf("callback drain closed registration before resident cleanup: %v", err)
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("transport fault closed resident: %v", err)
	}
}

func awaitOwnerServerHost(t *testing.T, entered <-chan context.Context) context.Context {
	t.Helper()
	select {
	case ctx := <-entered:
		return ctx
	case <-time.After(hanglimit.Duration):
		t.Fatal("host did not receive authenticated work")
		return nil
	}
}

func TestOwnerServerFixtureSelectsNativeContext(t *testing.T) {
	fixture := newOwnerServerFixture(t, &ownerServerTestHost{})
	operation := fixture.entry.operation
	selected := fixture.birthContext(t)
	if selected.OS != runtime.GOOS {
		t.Fatal("resident fixture selected a foreign operating system")
	}
	selected.ControlEnvironment = append(selected.ControlEnvironment, "OWNER_SERVER_FIXTURE_REHASH=positive")
	digest, err := selected.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digest == operation.Intent().Inputs.Context.SHA256 {
		t.Fatal("positive control did not change context bytes")
	}
	intent := operation.Intent()
	intent.Inputs.Context = infralaunch.LaunchContextReference{SHA256: digest}
	startupfixture.RefreshIntentDigest(t, &intent)
	positive, err := newRootOwnerOperation(intent, selected)
	if err != nil || positive.Intent() != intent || positive.Artifacts() != operation.Artifacts() {
		t.Fatalf("native context rehash failed or changed root/source identity: %v", err)
	}
	foreign := selected.Clone()
	if runtime.GOOS == "linux" {
		foreign.OS = "darwin"
	} else {
		foreign.OS = "linux"
	}
	digest, err = foreign.Digest()
	if err != nil {
		t.Fatal(err)
	}
	foreignIntent := intent
	foreignIntent.Inputs.Context = infralaunch.LaunchContextReference{SHA256: digest}
	startupfixture.RefreshIntentDigest(t, &foreignIntent)
	if _, err = newRootOwnerOperation(foreignIntent, foreign); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("foreign context did not refuse at native identity boundary: %v", err)
	}
}
