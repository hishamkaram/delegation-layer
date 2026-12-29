package infrastructure

import (
	"bufio"
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/leasefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprpc"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestReadOwnerArtifactsRequiresCurrentCanonicalSelection(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := stopRecordSnapshot(t, f.reader)
	artifacts, err := infraclient.ReadOwnerArtifacts(ctx, f.reader, f.auth.Request.Owner)
	if err != nil || artifacts != f.auth.Intent.Inputs.Artifacts {
		t.Fatalf("immutable owner artifacts changed: %+v %v", artifacts, err)
	}
	stale := f.auth.Request.Owner
	stale.Sequence++
	if artifacts, err = infraclient.ReadOwnerArtifacts(ctx, f.reader, stale); !errors.Is(err, task.ErrLockBusy) || artifacts != (infrastartup.Artifacts{}) {
		t.Fatalf("stale selection exposed another owner's artifacts: %+v %v", artifacts, err)
	}
	if !maps.Equal(before, stopRecordSnapshot(t, f.reader)) {
		t.Fatal("artifact observation changed canonical records")
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestReadOwnerArtifactsDoesNotTurnMissingEvidenceIntoArtifacts(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "unreadable", true: "missing"}[missing], func(t *testing.T) {
			f := newOwnerContactFixture(t)
			path := filepath.Join(f.reader.Root(), "infrastructure", recordpath.PublicationName(1))
			var err error
			if missing {
				err = os.Remove(path)
			} else {
				err = os.WriteFile(path, []byte("{}\n"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			artifacts, err := infraclient.ReadOwnerArtifacts(ctx, f.reader, f.auth.Request.Owner)
			if err == nil || artifacts != (infrastartup.Artifacts{}) {
				t.Fatalf("invalid evidence became helper selection: %+v %v", artifacts, err)
			}
			requireNoOwnerContactConnection(t, f.auth.Listener)
		})
	}
}

func TestOwnerStopAtBusyPreservesExactOwner(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := serveOwnerStopFixture(t, f, func(connection *net.UnixConn) error {
		request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopRequest](bufio.NewReader(connection))
		if err != nil {
			return err
		}
		return ownerframe.WriteOwnerFrame(connection, ownerStopFixtureReply(request, ownerframe.OwnerStopBusy))
	})
	result, err := shutdown.StopOwnerServingAt(ctx, f.reader, f.auth.Request.Owner)
	if err != nil || result.State != ownerstatus.OwnerStopBusy || result.Startup != f.auth.Request.Owner || result.Process != f.auth.Assumption.Process {
		t.Fatalf("bound busy stop lost original owner: %+v %v", result, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
	assertAvailable(t, f.lease.identity.Path(), false)
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestOwnerStopAtRefusesStaleSubjectBeforeContact(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := stopRecordSnapshot(t, f.reader)
	stale := f.auth.Request.Owner
	stale.Sequence++
	result, err := shutdown.StopOwnerServingAt(ctx, f.reader, stale)
	if !errors.Is(err, task.ErrLockBusy) || result.State != ownerstatus.OwnerStopUnknown || result.Startup != (infrastartup.StartupReference{}) {
		t.Fatalf("stale subject selected the current owner: %+v %v", result, err)
	}
	if !maps.Equal(before, stopRecordSnapshot(t, f.reader)) {
		t.Fatal("stale stop changed canonical records")
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestOwnerStopAtDoesNotContactConcurrentSuccessor(t *testing.T) {
	f, original := newOwnerStopReleasedSuccessorFixture(t)
	intent, err := f.journal.readIntent(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := infrastartup.OwnerEndpointPath(f.reader.Root(), 2)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	socket, err := sockets.Observe(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	assumption := f.auth.Assumption
	assumption.Startup = reference
	publication := f.auth.Publication
	publication.Startup = reference
	publication.AssumptionSHA256, err = assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	publication.Endpoint.Path = endpoint
	publication.Endpoint.SocketDev, publication.Endpoint.SocketInode = uint64(socket.Dev), uint64(socket.Ino)
	writeOwnerEvidenceFixture(t, f.journal, recordpath.AssumptionName(2), assumption)
	writeOwnerEvidenceFixture(t, f.journal, recordpath.PublicationName(2), publication)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	before := stopRecordSnapshot(t, f.reader)
	result, err := shutdown.StopOwnerServingAt(ctx, f.reader, original.Reference)
	if !errors.Is(err, task.ErrLockBusy) || result.State != ownerstatus.OwnerStopUnknown || result.Startup != (infrastartup.StartupReference{}) {
		t.Fatalf("stale A selected concurrent O2 for stop: %+v %v", result, err)
	}
	if !maps.Equal(before, stopRecordSnapshot(t, f.reader)) {
		t.Fatal("stale A stop changed O2 records")
	}
	requireNoOwnerContactConnection(t, listener)
}

func TestOwnerStopFixtureStartsAcceptAfterPreparation(t *testing.T) {
	f := newOwnerContactFixture(t)
	// The completed authentication/setup phase must not lend its old accept
	// deadline to the separately owned stop exchange.
	if err := f.auth.Listener.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	join := serveOwnerStopFixture(t, f, func(*net.UnixConn) error { return nil })
	address := &net.UnixAddr{Name: infrastartup.OwnerEndpointPath(f.auth.Root, 1), Net: "unix"}
	connection, err := net.DialUnix("unix", nil, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := connection.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = join(); err != nil {
		t.Fatalf("completed setup expired the stop accept turn: %v", err)
	}
}

// These same-process native peers own one finite exchange and join it before
// fixture cleanup. No resident process, daemon, provider or replacement starts.
func serveOwnerStopFixture(t *testing.T, f ownerContactFixture, handle func(*net.UnixConn) error) func() error {
	t.Helper()
	f.beginAccept(t)
	done := make(chan error, 1)
	go func() {
		connection, err := f.auth.Listener.AcceptUnix()
		if err != nil {
			done <- err
			return
		}
		if err = connection.SetDeadline(time.Now().Add(hanglimit.Duration)); err == nil {
			err = handle(connection)
		}
		done <- errors.Join(err, connection.Close())
	}()
	joined := false
	var result error
	join := func() error {
		if !joined {
			result, joined = <-done, true
		}
		return result
	}
	t.Cleanup(func() {
		if !joined {
			if err := f.auth.Listener.SetDeadline(time.Now()); err != nil {
				t.Error(err)
			}
		}
		if err := join(); err != nil {
			t.Errorf("stop fixture exchange: %v", err)
		}
	})
	return join
}

func ownerStopFixtureReply(request ownerframe.OwnerStopRequest, code ownerframe.OwnerStopCode) ownerframe.OwnerStopReply {
	return ownerframe.OwnerStopReply{StopProtocol: ownerwire.StopProtocol, RootID: request.RootID, Owner: request.Owner, PublicationSHA256: request.PublicationSHA256, Code: code}
}

func TestOwnerStopClientBusyPreservesOwnerServing(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := serveOwnerStopFixture(t, f, func(connection *net.UnixConn) error {
		request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopRequest](bufio.NewReader(connection))
		if err != nil {
			return err
		}
		if request.StopProtocol != 1 || request.RootID != f.reader.RootID() || request.Owner != f.auth.Request.Owner || request.PublicationSHA256 != f.auth.Request.PublicationSHA256 {
			return infraorigin.ErrIdentity
		}
		return ownerframe.WriteOwnerFrame(connection, ownerStopFixtureReply(request, ownerframe.OwnerStopBusy))
	})
	result, err := shutdown.StopOwnerServing(ctx, f.reader)
	if err != nil || result.State != ownerstatus.OwnerStopBusy || result.ProcessClosure != ownerstatus.OwnerProcessPending || result.Startup != f.auth.Request.Owner {
		t.Fatalf("verified busy stop changed its subject: %+v %v", result, err)
	}
	if result.Process != f.auth.Assumption.Process {
		t.Fatalf("busy result changed selected process: %+v", result.Process)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
	assertAvailable(t, f.lease.identity.Path(), false)
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestOwnerStopClientAcknowledgementDoesNotEstablishClosure(t *testing.T) {
	f := newOwnerContactFixture(t)
	// The finite context is a watchdog. Wait for ACK and same-connection EOF
	// before canceling; the held lease still forbids serving closure.
	before := stopRecordSnapshot(t, f.reader)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := serveOwnerStopFixture(t, f, func(connection *net.UnixConn) error {
		reader := bufio.NewReader(connection)
		request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopRequest](reader)
		if err != nil {
			return err
		}
		if err = ownerframe.WriteOwnerFrame(connection, ownerStopFixtureReply(request, ownerframe.OwnerStopAccepted)); err != nil {
			return err
		}
		if _, err = reader.ReadByte(); !errors.Is(err, io.EOF) {
			return errors.Join(infraorigin.ErrIdentity, err)
		}
		cancel()
		return nil
	})
	result, err := shutdown.StopOwnerServing(ctx, f.reader)
	if exchangeErr := join(); exchangeErr != nil {
		t.Fatalf("ACK/EOF boundary not established: %v; result %+v %v", exchangeErr, result, err)
	}
	var contactErr exchange.Error
	// Cancellation may retain concrete snapshot-read errors. The ACK/EOF
	// proof is independent of those observation diagnostics.
	if !errors.Is(err, context.Canceled) || errors.As(err, &contactErr) ||
		result.State != ownerstatus.OwnerStopUnknown || result.ProcessClosure != ownerstatus.OwnerProcessPending ||
		result.Startup != f.auth.Request.Owner || result.Process != f.auth.Assumption.Process {
		t.Errorf("verified ACK/held lease became closure or contact failure: %+v %v", result, err)
	}
	if !maps.Equal(before, stopRecordSnapshot(t, f.reader)) {
		t.Fatal("ACK/cancellation changed canonical records")
	}
	assertAvailable(t, f.lease.identity.Path(), false)
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestOwnerStopClientLostReplyDoesNotReplay(t *testing.T) {
	f := newOwnerContactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var received atomic.Int32
	join := serveOwnerStopFixture(t, f, func(connection *net.UnixConn) error {
		if _, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopRequest](bufio.NewReader(connection)); err != nil {
			return err
		}
		received.Add(1)
		return nil
	})
	result, err := shutdown.StopOwnerServing(ctx, f.reader)
	if !errors.Is(err, io.EOF) || errors.Is(err, infraorigin.ErrIdentity) || result.State != ownerstatus.OwnerStopUnknown || result.ProcessClosure != ownerstatus.OwnerProcessPending {
		t.Fatalf("lost reply changed owner state or transport cause: %+v %v", result, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
	if received.Load() != 1 {
		t.Fatalf("received %d stop requests", received.Load())
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func TestOwnerStopClientRequiresExactReplyEcho(t *testing.T) {
	for _, changed := range []string{"root", "owner", "publication"} {
		t.Run(changed, func(t *testing.T) {
			f := newOwnerContactFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			join := serveOwnerStopFixture(t, f, func(connection *net.UnixConn) error {
				request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopRequest](bufio.NewReader(connection))
				if err != nil {
					return err
				}
				reply := ownerStopFixtureReply(request, ownerframe.OwnerStopBusy)
				switch changed {
				case "root":
					reply.RootID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
				case "owner":
					reply.Owner.Sequence++
				case "publication":
					reply.PublicationSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
				}
				return ownerframe.WriteOwnerFrame(connection, reply)
			})
			result, err := shutdown.StopOwnerServing(ctx, f.reader)
			if !errors.Is(err, infraorigin.ErrIdentity) || result.State != ownerstatus.OwnerStopUnknown {
				t.Fatalf("foreign reply was accepted: %+v %v", result, err)
			}
			if err = join(); err != nil {
				t.Fatal(err)
			}
			requireNoOwnerContactConnection(t, f.auth.Listener)
		})
	}
}

func TestOwnerStopClientAuthenticatesNativePeerBeforeSending(t *testing.T) {
	f := ownerContactFixtureWithPeer(t, true)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	join := serveOwnerStopFixture(t, f, func(connection *net.UnixConn) error {
		var first [1]byte
		count, err := connection.Read(first[:])
		if count != 0 || !errors.Is(err, io.EOF) {
			return errors.New("unauthenticated peer received stop bytes")
		}
		return nil
	})
	result, err := shutdown.StopOwnerServing(ctx, f.reader)
	if !errors.Is(err, infraorigin.ErrIdentity) || result.State != ownerstatus.OwnerStopUnknown {
		t.Fatalf("wrong native peer accepted: %+v %v", result, err)
	}
	if err = join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerStopProcessBootRelationPrecedesPIDObservation(t *testing.T) {
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	// An invalid process reference cannot be interpreted before BootDifferent.
	selected := stoprecord.Locator{BootID: startupfixture.OtherStableBoot(t, boot), Assumption: infrastartup.StartupAssumption{Process: infrastartup.ProcessIdentity{PID: -1}}}
	present, err := stoprpc.ProcessPresent(t.Context(), selected)
	if present || !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("previous boot reached PID interpretation: present=%t error=%v", present, err)
	}
}

func TestOwnerStopClientRejectsUnboundedOrCanceledObservation(t *testing.T) {
	f := newOwnerContactFixture(t)
	for _, ctx := range []context.Context{nil, context.Background()} {
		if _, err := shutdown.StopOwnerServing(ctx, f.reader); !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("unbounded stop: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	cancel()
	canceled, stop := context.WithCancel(context.Background())
	stop()
	for _, ctx := range []context.Context{ctx, canceled} {
		if _, err := shutdown.StopOwnerServing(ctx, f.reader); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled stop: %v", err)
		}
	}
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func newOwnerStopEmptyReader(t *testing.T) *taskdir.ReadOnlyStore {
	t.Helper()
	root := filepath.Dir(leasefixture.Path(t))
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	})
	return reader
}

func TestOwnerStopClientNoIntentDoesNotMeanNoOwner(t *testing.T) {
	for _, residue := range []string{"empty lease", "busy lease", "malformed lease"} {
		t.Run(residue, func(t *testing.T) {
			reader := newOwnerStopEmptyReader(t)
			createOwnerStopResidue(t, reader.Root(), residue)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			result, err := shutdown.StopOwnerServing(ctx, reader)
			if err == nil || result.State != ownerstatus.OwnerStopUnknown || result.ProcessClosure != ownerstatus.OwnerProcessUnknown {
				t.Fatalf("unselected birth/owner residue became not-initialized: %+v %v", result, err)
			}
		})
	}
}

func createOwnerStopResidue(t *testing.T, root, residue string) {
	t.Helper()
	lease := filepath.Join(root, instancefile.Name)
	switch residue {
	case "empty lease":
		if err := os.WriteFile(lease, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	case "busy lease":
		acquire(t, lease)
	case "malformed lease":
		if err := os.Mkdir(lease, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOwnerStopClientContextRecordsAloneDoNotClaimBirth(t *testing.T) {
	reader := newOwnerStopEmptyReader(t)
	directory := filepath.Join(reader.Root(), "infrastructure")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	contextData := []byte("{\"future_context\":true}\n")
	name, err := recordpath.ContextName(infralaunch.LaunchContextReference{SHA256: taskdigest.ComputeSHA256(contextData)})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, name), contextData, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	result, err := shutdown.StopOwnerServing(ctx, reader)
	if err != nil || result.State != ownerstatus.OwnerNotInitialized || result.ProcessClosure != ownerstatus.OwnerProcessUnknown {
		t.Fatalf("context data was treated as a birth or process-closure claim: %+v %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(reader.Root(), instancefile.Name)); !os.IsNotExist(err) {
		t.Fatalf("no-intent observation created an instance lease: %v", err)
	}
}
