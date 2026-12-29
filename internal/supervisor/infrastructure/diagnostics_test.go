package infrastructure

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnerServerRequestDiagnosticDoesNotPoisonClosure(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	first := errors.New("untrusted request path must remain redacted")
	f.server.connectionFault(first)
	f.server.connectionFault(io.EOF)
	observed := f.server.diagnostic()
	if !errors.Is(observed, first) || strings.Contains(observed.Error(), first.Error()) {
		t.Fatalf("first bounded diagnostic lost or exposed: %v", observed)
	}
	if err := f.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatalf("diagnostic became closure fault: %v", err)
	}
	if !errors.Is(f.server.diagnostic(), first) {
		t.Fatal("drain erased diagnostic")
	}
}

func TestOwnerServerInjectedConnectionCloseFaultRemainsClosureFault(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	server := manuallyAcceptOwnerServerConnection(t, f)
	if !f.server.registerConnection(server) {
		t.Fatal("fixture connection not registered")
	}
	injected := errors.New("injected native close result")
	f.server.closeConnection = func(connection *net.UnixConn) error {
		if err := connection.Close(); err != nil {
			return err
		}
		// The fixture has proved real native closure before injecting a reported
		// failure. Production must still retain that failure as unresolved.
		return injected
	}
	f.expectedCleanupFault = injected
	f.server.finishConnection(server)
	f.server.connectionFault(io.EOF)
	if err := f.server.stopAcceptAndDrain(t.Context()); !errors.Is(err, injected) {
		t.Fatalf("close fault erased or replaced by disconnect: %v", err)
	}
}

func TestOwnerServerInjectedDeadlineWakeFaultRemainsClosureFault(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	server := manuallyAcceptOwnerServerConnection(t, f)
	if !f.server.registerConnection(server) {
		t.Fatal("fixture connection not registered")
	}
	injected := errors.New("injected native deadline wake failure")
	calls := 0
	f.server.wakeConnection = func(connection *net.UnixConn, _ time.Time) error {
		raw, err := connection.SyscallConn()
		if err != nil {
			return err
		}
		open := false
		if err = raw.Control(func(uintptr) { open = true }); err != nil {
			return err
		}
		if !open {
			return infraorigin.ErrIdentity
		}
		calls++
		return injected
	}
	f.expectedCleanupFault = injected
	f.server.stopAccepting() // Fault on an actually OPEN registered native FD.
	f.server.finishConnection(server)
	if err := f.server.stopAcceptAndDrain(t.Context()); !errors.Is(err, injected) {
		t.Fatalf("wake fault erased: %v", err)
	}
	if calls != 1 {
		t.Fatalf("native wake attempts=%d", calls)
	}
}

func manuallyAcceptOwnerServerConnection(t *testing.T, f *ownerServerFixture) *net.UnixConn {
	t.Helper()
	f.dial(t)
	if err := f.server.listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	server, err := f.server.listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.server.mu.Lock()
		_, registered := f.server.connections[server]
		f.server.mu.Unlock()
		if registered {
			f.server.finishConnection(server)
			return
		}
		// Unregistered excess connections belong only to this fixture. A completed
		// finisher may already have proved closure; never reinsert a closed FD.
		if err := server.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	return server
}

func TestOwnerServerNativePreauthCapIsIndependentAndBounded(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	for range workslots.PreauthLimit {
		connection := manuallyAcceptOwnerServerConnection(t, f)
		if !f.server.registerConnection(connection) {
			t.Fatal("pre-auth slot refused before limit")
		}
	}
	excess := manuallyAcceptOwnerServerConnection(t, f)
	if f.server.registerConnection(excess) {
		t.Fatal("pre-auth cap admitted excess physical connection")
	}
	f.server.mu.Lock()
	preauth := f.server.connectionCount(workslots.Preauth)
	total := len(f.server.connections)
	f.server.mu.Unlock()
	if preauth != workslots.PreauthLimit || total != workslots.PreauthLimit {
		t.Fatalf("unbounded pre-auth actors: %d/%d", preauth, total)
	}
}

func TestOwnerServerReservedControlCapacityRemainsBounded(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	request := f.request(t, ownerframe.OwnerStatus)
	for range workslots.ControlLimit {
		connection := manuallyAcceptOwnerServerConnection(t, f)
		if !f.server.registerConnection(connection) {
			t.Fatal("fixture pre-auth registration refused")
		}
		if _, err := f.server.acceptWork(t.Context(), connection, request); err != nil {
			t.Fatal(err)
		}
	}
	excess := manuallyAcceptOwnerServerConnection(t, f)
	if !f.server.registerConnection(excess) {
		t.Fatal("pre-auth unexpectedly counted admitted controls")
	}
	if _, err := f.server.acceptWork(t.Context(), excess, request); !errors.Is(err, workslots.ErrBusy) {
		t.Fatalf("control capacity admitted excess: %v", err)
	}
	f.server.mu.Lock()
	control := f.server.connectionCount(workslots.Control)
	preauth := f.server.connectionCount(workslots.Preauth)
	f.server.mu.Unlock()
	if control != workslots.ControlLimit || preauth != 1 {
		t.Fatalf("control/pre-auth counts=%d/%d", control, preauth)
	}
}

func TestOwnerServerBusyWriteRetainsExpiredOriginalDeadline(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	server := manuallyAcceptOwnerServerConnection(t, f)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Nanosecond))
	defer cancel()
	if err := f.server.setBusyDeadline(server, ctx); err != nil {
		t.Fatal(err)
	}
	reply := ownerframe.ReplyFor(f.request(t, ownerframe.OwnerEnsureOwn), ownerframe.OwnerBusy)
	if err := ownerframe.WriteOwnerFrame(server, reply); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Busy write renewed expired request budget: %v", err)
	}
}

func TestOwnerServerEmptyProbeDoesNotConsumeDiagnostic(t *testing.T) {
	for _, payload := range []string{"", "{", "not-json\n"} {
		t.Run(map[string]string{"": "empty", "{": "partial", "not-json\n": "malformed"}[payload], func(t *testing.T) {
			exerciseOwnerEmptyProbe(t, payload)
		})
	}
}

func exerciseOwnerEmptyProbe(t *testing.T, payload string) {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	client := f.dial(t)
	if err := f.server.listener.SetDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	server, err := f.server.listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.server.finishConnection(server) })
	if !f.server.registerConnection(server) {
		t.Fatal("probe not registered")
	}
	if payload != "" {
		if _, err = client.Write([]byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	if err = client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	f.server.handleConnection(t.Context(), server)
	if diagnostic := f.server.diagnostic(); (diagnostic != nil) != (payload != "") {
		t.Fatalf("payload=%q diagnostic=%v", payload, diagnostic)
	}
}

func TestOwnerServerConnectionCloseAndMapRemovalAreOneLockedPhase(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	connection := manuallyAcceptOwnerServerConnection(t, f)
	if !f.server.registerConnection(connection) {
		t.Fatal("fixture registration refused")
	}
	closed := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f.server.closeConnection = func(conn *net.UnixConn) error {
		err := conn.Close() // Real native Close, then gate its map-owner return.
		close(closed)
		<-release
		return err
	}
	finished := make(chan struct{})
	var joinOnce sync.Once
	join := func() {
		joinOnce.Do(func() {
			select {
			case <-finished:
			case <-time.After(hanglimit.Duration):
				f.retain = true
				t.Error("connection finisher did not join")
			}
		})
	}
	t.Cleanup(func() { unblock(); join() })
	go func() { f.server.finishConnection(connection); close(finished) }()
	select {
	case <-closed:
	case <-time.After(hanglimit.Duration):
		t.Fatal("native connection Close did not execute")
	}
	if f.server.mu.TryLock() {
		f.server.mu.Unlock()
		t.Fatal("closed registered connection was visible outside its owner lock")
	}
	drained := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		drained <- f.server.stopAcceptAndDrain(ctx)
	}()
	unblock()
	join()
	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("drain mistook owner close ordering for a cleanup fault: %v", err)
		}
	case <-time.After(hanglimit.Duration):
		f.retain = true
		t.Fatal("drain did not join")
	}
}

func TestOwnerServerRejectedConnectionsRaceDrainWithoutCleanupFault(t *testing.T) {
	for _, kind := range []string{"refused", "busy", "auth-rejected"} {
		t.Run(kind, func(t *testing.T) {
			for iteration := range 8 {
				t.Run(strconv.Itoa(iteration), func(t *testing.T) { exerciseOwnerServerRejectedDrain(t, kind) })
			}
		})
	}
}

func exerciseOwnerServerRejectedDrain(t *testing.T, kind string) {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	reserved := 0
	releaseCapacity := func() {
		for reserved > 0 {
			f.server.finishInitial()
			reserved--
		}
	}
	t.Cleanup(releaseCapacity)
	expected := ownerframe.OwnerRefused
	switch kind {
	case "refused":
		request.Context = infralaunch.LaunchContextReference{SHA256: strings.Repeat("f", 64)}
	case "busy":
		for range workslots.OperationLimit {
			if err := f.server.registerInitial(); err != nil {
				t.Fatal(err)
			}
			reserved++
		}
		expected = ownerframe.OwnerBusy
	case "auth-rejected":
		request.Client.PID++
	}
	closed := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f.server.closeConnection = func(connection *net.UnixConn) error { err := connection.Close(); close(closed); <-release; return err }
	t.Cleanup(unblock)
	f.start()
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != expected {
		t.Fatalf("%s code=%s want=%s", kind, reply.Code, expected)
	}
	select {
	case <-closed:
	case <-time.After(hanglimit.Duration):
		t.Fatal("rejected native connection did not close")
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	attempted := make(chan struct{})
	drained := make(chan error, 1)
	go func() { close(attempted); drained <- f.server.stopAcceptAndDrain(ctx) }()
	<-attempted
	unblock()
	releaseCapacity()
	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("%s close/drain produced a false cleanup fault: %v", kind, err)
		}
	case <-ctx.Done():
		f.retain = true
		t.Fatal(ctx.Err())
	}
}
