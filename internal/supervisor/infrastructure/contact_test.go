package infrastructure

import (
	"bufio"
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

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/authfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchangefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Same-process native socket/store composition proves contact fencing, not an
// independently born resident, process ancestry, daemon readiness or election.
type ownerContactFixture struct {
	auth    *authfixture.Fixture
	journal *intentJournal
	lease   *Lease
	reader  *taskdir.ReadOnlyStore
}

func newOwnerContactFixture(t *testing.T) ownerContactFixture {
	t.Helper()
	return ownerContactFixtureWithPeer(t, false)
}

func ownerContactFixtureWithPeer(t *testing.T, wrongPeer bool) ownerContactFixture {
	t.Helper()
	return ownerContactFixtureWithSelection(t, wrongPeer, "")
}

func ownerContactFixtureWithSelection(t *testing.T, wrongPeer bool, initial infrastartup.InitialOperationKind) ownerContactFixture {
	t.Helper()
	auth := authfixture.New(t)
	if err := auth.Client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := auth.Server.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := openIntentJournal(t.Context(), auth.Store, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lease, acquired, err := journal.tryAcquire(t.Context())
	if err != nil || !acquired {
		t.Fatalf("lease: %t %v", acquired, err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reference, _, err := journal.stageContext(t.Context(), contextForJournal(t, journal))
	if err != nil {
		t.Fatal(err)
	}
	auth.Intent.Inputs.Context = reference
	auth.Intent.Inputs.Initial = wirefixture.InitialOperation(journal.pin.RootID(), initial)
	if auth.Intent.Inputs.Initial != (infrastartup.InitialOperation{}) {
		auth.Intent.Protocol = infraprotocol.RecordProtocolVersion
	}
	if wrongPeer {
		auth.Assumption.Process.PID++
	}
	fixture := ownerContactFixture{auth: auth, journal: journal, lease: lease, reader: contextPassiveReader(t, journal)}
	recordOwnerContactFixture(t, fixture, wrongPeer)
	return fixture
}

func recordOwnerContactFixture(t *testing.T, f ownerContactFixture, wrongPeer bool) {
	t.Helper()
	auth, journal, lease := f.auth, f.journal, f.lease
	auth.Rebind(t)
	requireJournalPut(t, journal, lease, auth.Intent)
	assumed, err := infraprotocol.CanonicalStartupTime(auth.Assumption.AssumedAt)
	if err != nil {
		t.Fatal(err)
	}
	if wrongPeer {
		writeOwnerEvidenceFixture(t, journal, recordpath.AssumptionName(auth.Intent.Sequence), auth.Assumption)
	} else if _, err = journal.putAssumptionWithClock(t.Context(), lease, auth.Assumption, func() time.Time { return assumed }); err != nil {
		t.Fatal(err)
	}
	if _, err = journal.putPublication(t.Context(), lease, auth.Publication); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(auth.Publication.Endpoint.Path, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f ownerContactFixture) reply() ownerframe.OwnerReply {
	return ownerframe.OwnerReply{Protocol: ownerwire.Protocol, RootID: f.auth.Request.RootID, OwnerRef: f.auth.Request.Owner, PublicationSHA256: f.auth.Request.PublicationSHA256, Action: ownerframe.OwnerStatus, Code: ownerframe.OwnerOK}
}

func (f ownerContactFixture) beginAccept(t *testing.T) {
	t.Helper()
	// Authentication setup has its own completed accept. Start this turn's
	// existing I/O bound after durable fixture preparation, not before it.
	if err := f.auth.Listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
}

// The test creator joins the one bounded server turn before fixture cleanup.
func (f ownerContactFixture) serve(t *testing.T, handle func(*net.UnixConn, ownerframe.OwnerRequest) error) func() error {
	t.Helper()
	f.beginAccept(t)
	done := make(chan error, 1)
	go func() {
		connection, err := f.auth.Listener.AcceptUnix()
		if err != nil {
			done <- err
			return
		}
		if err = connection.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
			done <- errors.Join(err, connection.Close())
			return
		}
		request, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerRequest](bufio.NewReader(connection))
		if err == nil {
			err = handle(connection, request)
		}
		done <- errors.Join(err, connection.Close())
	}()
	joined := false
	var result error
	join := func() error {
		if !joined {
			result = <-done
			joined = true
		}
		return result
	}
	t.Cleanup(func() {
		if err := join(); err != nil {
			t.Errorf("contact fixture server: %v", err)
		}
	})
	return join
}

func TestOwnerContactAcceptsLiveOwnerAfterOriginalDeadline(t *testing.T) {
	f := newOwnerContactFixture(t)
	// Fixture preparation can outlive the handshake's accept phase. Contact
	// owns a fresh bounded server turn, independent of that earlier deadline.
	if err := f.auth.Listener.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	expired, err := f.auth.Intent.Expired(time.Now())
	if err != nil || !expired {
		t.Fatalf("fixture startup deadline must be past: %v", err)
	}
	join := f.serve(t, func(connection *net.UnixConn, request ownerframe.OwnerRequest) error {
		if request != f.auth.Request {
			return infraorigin.ErrIdentity
		}
		return ownerframe.WriteOwnerFrame(connection, f.reply())
	})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	reply, err := ownerrpc.Contact(ctx, f.reader, f.journal.pin, f.auth.Request)
	if err != nil || reply != f.reply() {
		t.Fatalf("live owner contact failed: %v", err)
	}
	if err := join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerContactRejectsBeforeSending(t *testing.T) {
	for _, changed := range []string{"reference", "publication", "client", "root", "invalid", "socket-mode", "socket-identity", "expired", "canceled", "nil-context"} {
		t.Run(changed, func(t *testing.T) {
			exerciseOwnerContactRefusal(t, changed)
		})
	}
}

func exerciseOwnerContactRefusal(t *testing.T, changed string) {
	t.Helper()
	f := newOwnerContactFixture(t)
	ctx, request := refusedOwnerContactRequest(t, f, changed)
	reply, err := ownerrpc.Contact(ctx, f.reader, f.journal.pin, request)
	expectsIdentity := changed != "expired" && changed != "canceled" && changed != "nil-context"
	if err == nil || reply != (ownerframe.OwnerReply{}) || errors.Is(err, infraorigin.ErrIdentity) != expectsIdentity || strings.Contains(err.Error(), f.auth.Root) {
		t.Fatalf("unsafe contact: zero=%t err=%v", reply == (ownerframe.OwnerReply{}), err)
	}
	if changed == "expired" && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("expiry cause lost")
	}
	if changed == "canceled" && !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation cause lost")
	}
	if changed == "nil-context" && !errors.Is(err, os.ErrInvalid) {
		t.Fatal("invalid context cause lost")
	}
	exchangefixture.RequireContactError(t, err)
	requireNoOwnerContactConnection(t, f.auth.Listener)
}

func requireNoOwnerContactConnection(t *testing.T, listener *net.UnixListener) {
	t.Helper()
	if err := listener.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	connection, acceptErr := listener.AcceptUnix()
	if acceptErr == nil {
		t.Error("refused contact dialed socket")
		if closeErr := connection.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		return
	}
	var timeout net.Error
	if !errors.As(acceptErr, &timeout) || !timeout.Timeout() {
		t.Fatalf("inspect pending contact connection: %v", acceptErr)
	}
}

func refusedOwnerContactRequest(t *testing.T, f ownerContactFixture, changed string) (context.Context, ownerframe.OwnerRequest) {
	t.Helper()
	request := f.auth.Request
	ctx := t.Context()
	switch changed {
	case "invalid":
		request.Action = "invalid"
	case "reference":
		request.Owner.Sequence++
	case "publication":
		request.PublicationSHA256 = strings.Repeat("f", 64)
	case "client":
		request.Client.StartToken = "fixture:spoofed"
	case "root":
		request.RootID = strings.Repeat("e", 32)
	case "socket-mode":
		if err := os.Chmod(f.auth.Publication.Endpoint.Path, 0o660); err != nil {
			t.Fatal(err)
		}
	case "socket-identity":
		replaceOwnerContactSocket(t, f.auth.Publication.Endpoint.Path)
	case "expired":
		request.Deadline = time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano)
	case "canceled":
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		cancel()
	case "nil-context":
		ctx = nil // Deliberately exercise the invalid context boundary.
	default:
		t.Fatal("unknown fixture")
	}
	return ctx, request
}

func TestOwnerContactRejectsReplySubjectAndCurrentChanges(t *testing.T) {
	for _, changed := range []string{"reply-root", "reply-epoch", "latest-epoch", "root-pin", "socket"} {
		t.Run(changed, func(t *testing.T) {
			f := newOwnerContactFixture(t)
			join := f.serve(t, func(connection *net.UnixConn, _ ownerframe.OwnerRequest) error {
				return f.replyAfterChange(t, connection, changed)
			})
			reply, err := ownerrpc.Contact(t.Context(), f.reader, f.journal.pin, f.auth.Request)
			if err == nil || reply != (ownerframe.OwnerReply{}) || strings.Contains(err.Error(), f.auth.Root) {
				t.Fatalf("stale reply accepted: %v", err)
			}
			exchangefixture.RequireContactError(t, err)
			if err := join(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func (f ownerContactFixture) replyAfterChange(t *testing.T, connection *net.UnixConn, changed string) error {
	reply := f.reply()
	switch changed {
	case "reply-root":
		reply.RootID = strings.Repeat("e", 32)
	case "reply-epoch":
		reply.OwnerRef.Epoch = strings.Repeat("e", 32)
	case "latest-epoch":
		next := f.auth.Intent
		next.Sequence++
		next.Epoch = strings.Repeat("e", 32)
		if _, err := f.journal.putIntent(t.Context(), f.lease, next); err != nil {
			return err
		}
	case "root-pin":
		return f.replyDuringRootReplacement(connection, reply)
	case "socket":
		replaceOwnerContactSocket(t, f.auth.Publication.Endpoint.Path)
	default:
		return infraorigin.ErrIdentity
	}
	return ownerframe.WriteOwnerFrame(connection, reply)
}

func (f ownerContactFixture) replyDuringRootReplacement(connection *net.UnixConn, reply ownerframe.OwnerReply) (resultErr error) {
	moved := f.auth.Root + "-moved"
	if err := os.Rename(f.auth.Root, moved); err != nil {
		return err
	}
	replaced := false
	defer func() {
		if replaced {
			resultErr = errors.Join(resultErr, os.Remove(f.auth.Root))
		}
		resultErr = errors.Join(resultErr, os.Rename(moved, f.auth.Root))
	}()
	if err := os.Mkdir(f.auth.Root, 0o700); err != nil {
		return err
	}
	replaced = true
	if err := ownerframe.WriteOwnerFrame(connection, reply); err != nil {
		return err
	}
	return awaitOwnerContactEOF(connection)
}

func awaitOwnerContactEOF(connection *net.UnixConn) error {
	var data [1]byte
	n, err := connection.Read(data[:])
	if n != 0 || !errors.Is(err, io.EOF) {
		return errors.Join(infraorigin.ErrIdentity, err)
	}
	return nil
}

func replaceOwnerContactSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+"-saved"); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerContactAuthenticatesPeerBeforeSending(t *testing.T) {
	f := ownerContactFixtureWithPeer(t, true)
	f.beginAccept(t)
	observed := make(chan error, 1)
	go func() {
		connection, err := f.auth.Listener.AcceptUnix()
		if err != nil {
			observed <- err
			return
		}
		if err = connection.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
			observed <- errors.Join(err, connection.Close())
			return
		}
		var data [1]byte
		n, readErr := connection.Read(data[:])
		if n != 0 {
			readErr = errors.New("unauthenticated peer received request bytes")
		}
		if n == 0 && errors.Is(readErr, io.EOF) {
			readErr = nil
		}
		observed <- errors.Join(readErr, connection.Close())
	}()
	joined := false
	join := func() {
		if !joined {
			if err := <-observed; err != nil {
				t.Error(err)
			}
			joined = true
		}
	}
	t.Cleanup(join)
	reply, err := ownerrpc.Contact(t.Context(), f.reader, f.journal.pin, f.auth.Request)
	if !errors.Is(err, infraorigin.ErrIdentity) || reply != (ownerframe.OwnerReply{}) {
		t.Fatalf("wrong native peer accepted: %v", err)
	}
	exchangefixture.RequireContactError(t, err)
	join()
}

func TestOwnerContactCancellationWakesAndJoinsSocket(t *testing.T) {
	for _, wireDeadline := range []bool{false, true} {
		t.Run(map[bool]string{false: "caller cancellation", true: "wire deadline"}[wireDeadline], func(t *testing.T) { exerciseOwnerContactCancellation(t, wireDeadline) })
	}
}

func exerciseOwnerContactCancellation(t *testing.T, wireDeadline bool) {
	t.Helper()
	f := newOwnerContactFixture(t)
	request := f.auth.Request
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if wireDeadline {
		request.Deadline = time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339Nano)
	}
	join := f.serve(t, func(connection *net.UnixConn, _ ownerframe.OwnerRequest) error {
		if !wireDeadline {
			cancel()
		}
		return awaitOwnerContactEOF(connection)
	})
	reply, err := ownerrpc.Contact(ctx, f.reader, f.journal.pin, request)
	expected := context.Canceled
	if wireDeadline {
		expected = context.DeadlineExceeded
	}
	if !errors.Is(err, expected) || errors.Is(err, infraorigin.ErrIdentity) || reply != (ownerframe.OwnerReply{}) {
		t.Fatalf("bounded contact: zero=%t err=%v", reply == (ownerframe.OwnerReply{}), err)
	}
	exchangefixture.RequireContactError(t, err)
	if joinErr := join(); joinErr != nil {
		t.Fatal(joinErr)
	}
}

func TestOwnerContactTransportEOFDoesNotClaimIdentity(t *testing.T) {
	f := newOwnerContactFixture(t)
	join := f.serve(t, func(*net.UnixConn, ownerframe.OwnerRequest) error { return nil })
	reply, err := ownerrpc.Contact(t.Context(), f.reader, f.journal.pin, f.auth.Request)
	if !errors.Is(err, io.EOF) || errors.Is(err, infraorigin.ErrIdentity) || reply != (ownerframe.OwnerReply{}) {
		t.Fatalf("transport EOF misclassified: zero=%t err=%v", reply == (ownerframe.OwnerReply{}), err)
	}
	exchangefixture.RequireContactError(t, err)
	if err := join(); err != nil {
		t.Fatal(err)
	}
}

type contactPinSequence struct {
	store  *taskdir.ReadOnlyStore
	calls  int
	before func(int) error
}

func (s *contactPinSequence) PinRootContext(ctx context.Context) (taskdir.RootPin, error) {
	s.calls++
	if s.before != nil {
		if err := s.before(s.calls); err != nil {
			return taskdir.RootPin{}, err
		}
	}
	return s.store.PinRootContext(ctx)
}

func TestOwnerClosedEndpointRequiresFinalNativeRootPin(t *testing.T) {
	f := newOwnerContactFixture(t)
	if err := os.Remove(f.auth.Publication.Endpoint.Path); err != nil {
		t.Fatal(err)
	}
	moved := f.auth.Root + "-moved"
	replaced := false
	t.Cleanup(func() {
		if replaced {
			if err := os.Remove(f.auth.Root); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Error(err)
				return
			}
			if err := os.Rename(moved, f.auth.Root); err != nil {
				t.Error(err)
			}
		}
	})
	observer := &contactPinSequence{store: f.reader, before: func(call int) error {
		if call != 2 {
			return nil
		}
		if err := os.Rename(f.auth.Root, moved); err != nil {
			return err
		}
		replaced = true
		return os.Mkdir(f.auth.Root, 0o700)
	}}
	err := sockets.RequireClosedOrMatching(t.Context(), observer, f.journal.pin, f.auth.Publication.Endpoint)
	if err == nil || observer.calls != 2 {
		t.Fatalf("closed endpoint skipped final native root observation: calls=%d err=%v", observer.calls, err)
	}
}

func TestOwnerClosedEndpointDoesNotTreatPinAbsenceAsSocketAbsence(t *testing.T) {
	f := newOwnerContactFixture(t)
	moved := f.auth.Root + "-moved"
	if err := os.Rename(f.auth.Root, moved); err != nil {
		t.Fatal(err)
	}
	restored := false
	t.Cleanup(func() {
		if !restored {
			if err := os.Rename(moved, f.auth.Root); err != nil {
				t.Error(err)
			}
		}
	})
	observer := &contactPinSequence{store: f.reader, before: func(call int) error {
		if call == 2 {
			if err := os.Rename(moved, f.auth.Root); err != nil {
				return err
			}
			restored = true
		}
		return nil
	}}
	err := sockets.RequireClosedOrMatching(t.Context(), observer, f.journal.pin, f.auth.Publication.Endpoint)
	if !errors.Is(err, os.ErrNotExist) || observer.calls != 1 {
		t.Fatalf("root absence was mistaken for endpoint closure: calls=%d err=%v", observer.calls, err)
	}
}

type initialContactCase struct {
	name, mutation                                                     string
	code                                                               ownerframe.OwnerReplyCode
	initial                                                            infrastartup.InitialOperationKind
	fresh, unclassified, wrongOperation, wrongContext, explicitDefault bool
	valid                                                              bool
}

func TestOwnerInitialFailureEndpointAfterReply(t *testing.T) {
	for _, row := range []initialContactCase{
		{name: "absent-fault", mutation: "absent", code: ownerframe.OwnerFault, valid: true},
		{name: "absent-busy", mutation: "absent", code: ownerframe.OwnerBusy, valid: true},
		{name: "absent-incompatible", mutation: "absent", code: ownerframe.OwnerIncompatible, valid: true},
		{name: "absent-timeout", mutation: "absent", code: ownerframe.OwnerTimeout, valid: true},
		{name: "absent-manual-report", mutation: "absent", code: ownerframe.OwnerFault, initial: infrastartup.InitialMigrateOwn, valid: true},
		{name: "live-same-socket", code: ownerframe.OwnerFault, valid: true},
		{name: "explicit-default", mutation: "absent", code: ownerframe.OwnerFault, explicitDefault: true, valid: true},
		{name: "success-strict", mutation: "absent", code: ownerframe.OwnerOK, unclassified: true},
		{name: "pending-strict", mutation: "absent", code: ownerframe.OwnerPending, unclassified: true},
		{name: "refused-strict", mutation: "absent", code: ownerframe.OwnerRefused, unclassified: true},
		{name: "unclassified-strict", mutation: "absent", code: ownerframe.OwnerFault, unclassified: true},
		{name: "fresh-strict", mutation: "absent", code: ownerframe.OwnerFault, fresh: true},
		{name: "operation-mismatch-strict", mutation: "absent", code: ownerframe.OwnerFault, wrongOperation: true},
		{name: "context-mismatch-strict", mutation: "absent", code: ownerframe.OwnerFault, wrongContext: true},
		{name: "replacement-socket", mutation: "socket", code: ownerframe.OwnerFault},
		{name: "replacement-file", mutation: "file", code: ownerframe.OwnerFault},
		{name: "same-socket-wrong-mode", mutation: "mode", code: ownerframe.OwnerFault},
		{name: "changed-owner", mutation: "owner", code: ownerframe.OwnerFault},
		{name: "changed-publication", mutation: "publication", code: ownerframe.OwnerFault},
		{name: "root-replaced", mutation: "root", code: ownerframe.OwnerFault},
	} {
		t.Run(row.name, func(t *testing.T) { exerciseInitialContactCase(t, row) })
	}
}

func exerciseInitialContactCase(t *testing.T, row initialContactCase) {
	t.Helper()
	f := ownerContactFixtureWithSelection(t, false, row.initial)
	request, reply := initialFailureContactFrames(t, f, row)
	received := make(chan struct{}, 1)
	proceed := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	var frames atomic.Int32
	joinServer := f.serve(t, func(connection *net.UnixConn, actual ownerframe.OwnerRequest) error {
		frames.Add(1)
		if actual != request {
			return infraorigin.ErrIdentity
		}
		received <- struct{}{}
		<-proceed
		return ownerframe.WriteOwnerFrame(connection, reply)
	})
	done := make(chan struct{})
	var got ownerframe.OwnerReply
	var contactErr error
	var joinOnce sync.Once
	joinClient := func() {
		joinOnce.Do(func() {
			select {
			case <-done:
			case <-time.After(hanglimit.Duration):
				t.Error("contact client did not join")
			}
		})
	}
	t.Cleanup(func() { release(); joinClient() })
	go func() { got, contactErr = ownerrpc.Contact(t.Context(), f.reader, f.journal.pin, request); close(done) }()
	select {
	case <-received:
	case <-time.After(hanglimit.Duration):
		t.Fatal("native request never reached reply mutation boundary")
	}
	mutateInitialContactEndpoint(t, f, row.mutation)
	release()
	joinClient()
	if err := joinServer(); err != nil {
		t.Fatal(err)
	}
	if frames.Load() != 1 {
		t.Fatalf("contact sent %d frames", frames.Load())
	}
	if row.valid {
		if contactErr != nil || got != reply {
			t.Fatalf("classified initial failure lost: got=%v err=%v", got, contactErr)
		}
	} else {
		if contactErr == nil || got != (ownerframe.OwnerReply{}) {
			t.Fatalf("stale endpoint/subject accepted: got=%v err=%v", got, contactErr)
		}
		exchangefixture.RequireContactError(t, contactErr)
	}
}

func initialFailureContactFrames(t *testing.T, f ownerContactFixture, row initialContactCase) (ownerframe.OwnerRequest, ownerframe.OwnerReply) {
	t.Helper()
	request := f.auth.Request
	request.Action = ownerframe.PreparationAction(f.auth.Intent.Inputs.Initial)
	request.Source = f.auth.Intent.Inputs.Initial.Source
	if !row.fresh {
		request.InitialResultFor = request.Owner
	}
	if row.explicitDefault {
		request.Context = f.auth.Intent.Inputs.Context
	}
	if row.wrongOperation {
		request.Action = ownerframe.OwnerRecoverSaved
		request.Source = infrabinding.SavedBindingSource{RootID: request.RootID, Kind: infrabinding.SavedBindingTaskMetadata, OwnerID: strings.Repeat("b", 32), BindingSHA256: wirefixture.OwnerWireDigest}
	}
	if row.wrongContext {
		selected := contextForJournal(t, f.journal)
		selected.ControlEnvironment = []string{"CONTEXT=other"}
		reference, _, err := f.journal.stageContext(t.Context(), selected)
		if err != nil {
			t.Fatal(err)
		}
		request.Context = reference
	}
	reply := ownerframe.ReplyFor(request, row.code)
	reply.Target = infraorigin.Record{Root: f.journal.pin.Root(), RootID: f.journal.pin.RootID()}
	reply.Startup = request.Owner
	if !row.unclassified {
		reply.Failure = infrapreparation.PreparationFailure{IndependentFault: true}
	}
	if row.code == ownerframe.OwnerBusy {
		reply.Failure = infrapreparation.PreparationFailure{Causes: infrapreparation.PreparationCauseLockBusy}
	}
	if row.code == ownerframe.OwnerOK {
		reply.Disposition = infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}
	}
	if row.initial == infrastartup.InitialMigrateOwn {
		reply.Report = infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationMigrated, Legacy: infrapreparation.ManualMigrationLegacyRecovered, Active: infrapreparation.ManualMigrationActiveNone}
	}
	return request, reply
}

func mutateInitialContactEndpoint(t *testing.T, f ownerContactFixture, mutation string) {
	t.Helper()
	path := f.auth.Publication.Endpoint.Path
	switch mutation {
	case "":
		return
	case "absent":
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	case "socket":
		replaceOwnerContactSocket(t, path)
	case "file":
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("owned replacement"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "mode":
		if err := os.Chmod(path, 0o660); err != nil {
			t.Fatal(err)
		}
	case "owner":
		mutateInitialOwnerHead(t, f)
	case "publication":
		mutateInitialPublication(t, f)
	case "root":
		replaceInitialContactRoot(t, f)

	default:
		t.Fatal("unknown mutation")
	}
}

func mutateInitialOwnerHead(t *testing.T, f ownerContactFixture) {
	t.Helper()
	next := f.auth.Intent
	next.Sequence++
	next.Epoch = strings.Repeat("e", 32)
	if _, err := f.journal.putIntent(t.Context(), f.lease, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.auth.Publication.Endpoint.Path); err != nil {
		t.Fatal(err)
	}
}

func mutateInitialPublication(t *testing.T, f ownerContactFixture) {
	t.Helper()
	next := f.auth.Publication
	next.Endpoint.SocketInode++
	data, err := controlrecord.MarshalCanonical(next)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.journal.pin.Root(), "infrastructure", recordpath.PublicationName(next.Startup.Sequence)), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(f.auth.Publication.Endpoint.Path); err != nil {
		t.Fatal(err)
	}
}

func replaceInitialContactRoot(t *testing.T, f ownerContactFixture) {
	t.Helper()
	moved := f.auth.Root + "-moved"
	if err := os.Rename(f.auth.Root, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(f.auth.Root); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
			return
		}
		if err := os.Rename(moved, f.auth.Root); err != nil {
			t.Error(err)
		}
	})
	if err := os.Mkdir(f.auth.Root, 0o700); err != nil {
		t.Fatal(err)
	}
}
