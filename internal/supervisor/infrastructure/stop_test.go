package infrastructure

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnerStopAndOperationAdmissionAreAtomic(t *testing.T) {
	for _, order := range []string{"admit-first", "stop-first", "concurrent"} {
		t.Run(order, func(t *testing.T) {
			f := newOwnerServerFixture(t, &ownerServerTestHost{})
			if _, err := f.server.prepareInitial(t.Context()); err != nil {
				t.Fatal(err)
			}
			connection := manuallyAcceptOwnerServerConnection(t, f)
			if !f.server.registerConnection(connection) {
				t.Fatal("native fixture connection refused")
			}
			var admitted error
			var stopped ownerframe.OwnerStopCode
			switch order {
			case "admit-first":
				admitted = f.server.admitConnection(connection, ownerframe.OwnerEnsureOwn)
				stopped = f.server.commitOwnerStop()
			case "stop-first":
				stopped = f.server.commitOwnerStop()
				admitted = f.server.admitConnection(connection, ownerframe.OwnerEnsureOwn)
			default:
				start := make(chan struct{})
				admissionDone := make(chan error, 1)
				stopDone := make(chan ownerframe.OwnerStopCode, 1)
				go func() { <-start; admissionDone <- f.server.admitConnection(connection, ownerframe.OwnerEnsureOwn) }()
				go func() { <-start; code := f.server.commitOwnerStop(); stopDone <- code }()
				close(start)
				admitted, stopped = <-admissionDone, <-stopDone
			}
			if stopped == ownerframe.OwnerStopAccepted {
				if !errors.Is(admitted, os.ErrClosed) {
					t.Fatalf("committed stop overlapped admitted work: %v", admitted)
				}
			} else if stopped != ownerframe.OwnerStopBusy || admitted != nil || f.server.isClosing() {
				t.Fatalf("active operation changed stop state: code=%s admission=%v", stopped, admitted)
			}
			f.server.finishConnection(connection)
		})
	}
}

func TestOwnerStopRetainsStartToWaitRegistrationSlot(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	connection := manuallyAcceptOwnerServerConnection(t, f)
	if !f.server.registerConnection(connection) {
		t.Fatal("native fixture connection refused")
	}
	if err := f.server.admitConnection(connection, ownerframe.OwnerEnsureOwn); err != nil {
		t.Fatal(err)
	}
	if code := f.server.commitOwnerStop(); code != ownerframe.OwnerStopBusy || f.server.isClosing() {
		t.Fatal("operation lost custody before Wait registration")
	}
	done := make(chan struct{})
	defer close(done)
	if err := f.server.waits.RegisterDaemonWait(f.root, os.Getpid(), done); err != nil {
		t.Fatal(err)
	}
	f.server.finishConnection(connection)
	code := f.server.commitOwnerStop()
	if code != ownerframe.OwnerStopAccepted {
		t.Fatalf("settled operation refused stop: code=%s", code)
	}
	assertOwnerStopRetainsDaemonWait(t, f.server, done)
}

func assertOwnerStopRetainsDaemonWait(t *testing.T, server *ownerServer, done <-chan struct{}) {
	t.Helper()
	server.waits.mu.Lock()
	registration, retained := server.waits.active[done]
	server.waits.mu.Unlock()
	if !retained || registration.pid != os.Getpid() {
		t.Fatalf("stop lost the original daemon completion: retained=%t pid=%d", retained, registration.pid)
	}
}

func TestOwnerStopReportsCleanupFaultAndIgnoresOrdinaryDiagnostic(t *testing.T) {
	for _, cleanupFault := range []bool{false, true} {
		t.Run(map[bool]string{false: "diagnostic", true: "native-close-fault"}[cleanupFault], func(t *testing.T) {
			f := newOwnerServerFixture(t, &ownerServerTestHost{})
			if _, err := f.server.prepareInitial(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.server.connectionFault(io.EOF)
			want := ownerframe.OwnerStopAccepted
			if cleanupFault {
				connection := manuallyAcceptOwnerServerConnection(t, f)
				if !f.server.registerConnection(connection) {
					t.Fatal("native fixture connection refused")
				}
				fault := errors.New("native close reported a release fault")
				f.expectedCleanupFault = fault
				f.server.closeConnection = func(connection *net.UnixConn) error { return errors.Join(connection.Close(), fault) }
				f.server.finishConnection(connection)
				want = ownerframe.OwnerStopFault
			}
			if code := f.server.commitOwnerStop(); code != want {
				t.Fatalf("stop changed fault classification: got=%s want=%s", code, want)
			}
		})
	}
}

func TestOwnerStopFullControlCapacityReturnsAuthenticatedBusy(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	controls := holdOwnerStopControlCapacity(t, f)
	f.start()
	if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopBusy {
		t.Fatalf("full control capacity did not return authenticated busy: %+v", reply)
	}
	if f.server.isClosing() {
		t.Fatal("full control capacity stopped serving admission")
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("busy stop changed resident ownership: %v", err)
	}
	if diagnostic := f.server.diagnostic(); diagnostic != nil {
		t.Fatalf("ordinary capacity refusal became an operational fault: %v", diagnostic)
	}
	f.server.mu.Lock()
	controlCount := f.server.connectionCount(workslots.Control)
	f.server.mu.Unlock()
	if controlCount != workslots.ControlLimit {
		t.Fatalf("busy stop changed admitted control slots: %d", controlCount)
	}
	for _, connection := range controls {
		f.server.finishConnection(connection)
	}
	if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopAccepted {
		t.Fatalf("released control capacity did not admit stop: %+v", reply)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := f.server.stopAcceptAndDrain(ctx); err != nil {
		t.Fatalf("stop did not drain its actual connections: %v", err)
	}
}

func TestOwnerStopFullControlCapacityAuthenticatesBeforeBusy(t *testing.T) {
	for _, change := range []struct {
		name   string
		mutate func(*ownerframe.OwnerStopRequest)
	}{
		{"root", func(request *ownerframe.OwnerStopRequest) { request.RootID = strings.Repeat("b", 32) }},
		{"owner", func(request *ownerframe.OwnerStopRequest) { request.Owner.Sequence++ }},
		{"publication", func(request *ownerframe.OwnerStopRequest) { request.PublicationSHA256 = strings.Repeat("c", 64) }},
		{"peer", func(request *ownerframe.OwnerStopRequest) { request.Client.PID++ }},
	} {
		t.Run(change.name, func(t *testing.T) {
			f := newOwnerServerFixture(t, &ownerServerTestHost{})
			if _, err := f.server.prepareInitial(t.Context()); err != nil {
				t.Fatal(err)
			}
			holdOwnerStopControlCapacity(t, f)
			request := ownerStopServerRequest(t, f)
			change.mutate(&request)
			f.start()
			connection := f.dial(t)
			if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
				t.Fatal(err)
			}
			if reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopReply](bufio.NewReader(connection)); !errors.Is(err, io.EOF) {
				t.Fatalf("unauthenticated capacity request received a reply: %+v err=%v", reply, err)
			}
			if f.server.isClosing() || f.server.diagnostic() == nil {
				t.Fatal("authentication refusal changed serving state or lost its diagnostic")
			}
		})
	}
}

// Each retained slot has a real Unix connection, native peer authentication and
// the production store's exact publication subject. Fixture cleanup owns their
// closure even if the request or an assertion fails before explicit release.
func holdOwnerStopControlCapacity(t *testing.T, f *ownerServerFixture) []*net.UnixConn {
	t.Helper()
	request := f.request(t, ownerframe.OwnerStatus)
	var controls []*net.UnixConn
	for range workslots.ControlLimit {
		connection := manuallyAcceptOwnerServerConnection(t, f)
		if !f.server.registerConnection(connection) {
			t.Fatal("control fixture registration refused before capacity")
		}
		if _, err := f.server.acceptWork(t.Context(), connection, request); err != nil {
			t.Fatalf("authenticated control refused before capacity: %v", err)
		}
		controls = append(controls, connection)
	}
	return controls
}

// The stop envelope evolves independently of preparation wire versions. This
// fixture exercises an authenticated native connection, not process closure.
func TestOwnerStopProtocolIsAcceptedBeforePreparationVersion(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	subject := f.request(t, ownerframe.OwnerStatus)
	packet := struct {
		StopProtocol      int                           `json:"stop_protocol"`
		RootID            string                        `json:"root_id"`
		Owner             infrastartup.StartupReference `json:"owner"`
		PublicationSHA256 string                        `json:"publication_sha256"`
		Client            infrastartup.ProcessIdentity  `json:"client"`
		Deadline          string                        `json:"deadline"`
	}{1, subject.RootID, subject.Owner, subject.PublicationSHA256, subject.Client, subject.Deadline}
	data, err := json.Marshal(packet)
	if err != nil {
		t.Fatal(err)
	}
	connection := f.dial(t)
	if _, err = connection.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
	wire, err := bufio.NewReader(connection).ReadBytes('\n')
	if err != nil {
		t.Fatalf("stable stop rejected as preparation protocol: %v", err)
	}
	var reply struct {
		StopProtocol      int                           `json:"stop_protocol"`
		RootID            string                        `json:"root_id"`
		Owner             infrastartup.StartupReference `json:"owner"`
		PublicationSHA256 string                        `json:"publication_sha256"`
		Code              string                        `json:"code"`
	}
	if err = json.Unmarshal(wire, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.StopProtocol != 1 || reply.RootID != subject.RootID || reply.Owner != subject.Owner || reply.PublicationSHA256 != subject.PublicationSHA256 || reply.Code != "accepted" {
		t.Fatalf("stop acknowledgement changed its authenticated subject: %+v", reply)
	}
	if !f.server.isClosing() {
		t.Fatal("accepted stop left new operation admission open")
	}
}

func stopServerFixture(t *testing.T, f *ownerServerFixture) ownerframe.OwnerStopReply {
	t.Helper()
	request := ownerStopServerRequest(t, f)
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	reply, err := ownerframe.ReadOwnerFrame[ownerframe.OwnerStopReply](bufio.NewReader(connection))
	if err != nil {
		t.Fatalf("stop reply failed: EOF=%t err=%v", errors.Is(err, io.EOF), err)
	}
	if reply.RootID != request.RootID || reply.Owner != request.Owner || reply.PublicationSHA256 != request.PublicationSHA256 {
		t.Fatal("stop changed authenticated subject")
	}
	return reply
}

func ownerStopServerRequest(t *testing.T, f *ownerServerFixture) ownerframe.OwnerStopRequest {
	t.Helper()
	subject := f.request(t, ownerframe.OwnerStatus)
	return ownerframe.OwnerStopRequest{StopProtocol: 1, RootID: subject.RootID, Owner: subject.Owner, PublicationSHA256: subject.PublicationSHA256, Client: subject.Client, Deadline: subject.Deadline}
}

func TestOwnerStopBusyPreservesServingUntilInitialCompletes(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		entered <- ctx
		<-release
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	_, done, join := startOwnerRuntimeTest(t, f)
	t.Cleanup(unblock)
	awaitOwnerServerHost(t, entered)
	if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopBusy || f.server.isClosing() {
		t.Fatalf("busy stop changed serving admission: %+v", reply)
	}
	unblock()
	select {
	case <-f.server.result.Done():
	case <-time.After(hanglimit.Duration):
		t.Fatal("initial preparation did not settle")
	}
	if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopAccepted {
		t.Fatalf("settled stop refused: %+v", reply)
	}
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("accepted stop did not drain")
	}
	if err := join(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerStopBeforeInitialRegistrationRemainsBusy(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	code := f.server.commitOwnerStop()
	if code != ownerframe.OwnerStopBusy || f.server.isClosing() {
		t.Fatal("unregistered initial preparation lost serving admission")
	}
}

func TestOwnerStopKeepsLiveWaitForRuntimeCollection(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer close(done)
	if err := f.server.waits.RegisterDaemonWait(f.root, os.Getpid(), done); err != nil {
		t.Fatal(err)
	}
	f.start()
	reply := stopServerFixture(t, f)
	if reply.Code != ownerframe.OwnerStopAccepted {
		t.Fatalf("stop discarded actual wait custody: %+v", reply)
	}
	assertOwnerStopRetainsDaemonWait(t, f.server, done)
	select {
	case <-done:
		t.Fatal("stop synthesized native Wait completion")
	default:
	}
}

// holdAnsweredConnections keeps the resident from finishing a connection after
// its reply is on the wire, the state a caller sees when it acts on that reply
// before the resident's own bookkeeping ends.
func holdAnsweredConnections(t *testing.T, f *ownerServerFixture) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	reply, upgrade := f.server.writeReply, f.server.writeUpgradeFrame
	f.server.writeReply = func(connection *net.UnixConn, frame ownerframe.OwnerReply) error {
		defer func() { <-gate }()
		return reply(connection, frame)
	}
	f.server.writeUpgradeFrame = func(connection *net.UnixConn, frame ownerframe.OwnerUpgradeReply) error {
		defer func() { <-gate }()
		return upgrade(connection, frame)
	}
	return release
}

func answeredOwnerRequest(t *testing.T, f *ownerServerFixture) ownerframe.OwnerReply {
	t.Helper()
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
		t.Fatal(err)
	}
	return readServerReply(t, connection)
}

// A caller that has its answer may stop the resident at once. The unfinished
// connection still drains; it is not work the stop could interrupt.
func TestOwnerStopAcceptsOnceEveryOperationIsAnswered(t *testing.T) {
	var calls atomic.Int32
	for name, answered := range map[string]func(*testing.T, *ownerServerFixture){
		"preparation": func(t *testing.T, f *ownerServerFixture) {
			if reply := answeredOwnerRequest(t, f); reply.Code != ownerframe.OwnerOK {
				t.Fatalf("preparation refused: %+v", reply)
			}
		},
		"upgrade": func(t *testing.T, f *ownerServerFixture) {
			if reply := readUpgradeReply(t, f, upgradeRequestFixture(t, f, infraupgrade.UpgradeEnsure)); reply.Outcome.Condition != infraupgrade.UpgradeOK {
				t.Fatalf("upgrade refused: %+v", reply)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOwnerServerFixture(t, &ownerServerTestHost{})
			f.server.host = checkedUpgradeFixtureHost(t, f, &calls)
			if _, err := f.server.prepareInitial(t.Context()); err != nil {
				t.Fatal(err)
			}
			release := holdAnsweredConnections(t, f)
			f.start()
			answered(t, f)
			if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopAccepted {
				t.Fatalf("answered operation refused stop: %+v", reply)
			}
			expired, cancelExpired := context.WithCancel(t.Context())
			cancelExpired()
			if err := f.server.stopAcceptAndDrain(expired); !errors.Is(err, context.Canceled) {
				t.Fatalf("stop drained a connection that is still open: %v", err)
			}
			release()
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			if err := f.server.stopAcceptAndDrain(ctx); err != nil {
				t.Fatalf("answered connection did not drain: %v", err)
			}
		})
	}
}

func TestOwnerStopRefusesAnUpgradeWithoutItsResult(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	entered, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(release)
	f.server.host = upgradeTestHost{EntryHost: f.server.host, execute: func(context.Context, Operation, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, ResidentGuards, DaemonWaitOwner) (infraupgrade.UpgradeOutcome, error) {
		close(entered)
		<-finish
		return infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeOK, Disposition: infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}}, nil
	}}
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start()
	if err := ownerframe.WriteOwnerFrame(f.dial(t), upgradeRequestFixture(t, f, infraupgrade.UpgradeEnsure)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("upgrade did not reach its host")
	}
	if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopBusy {
		t.Fatalf("stop ignored an upgrade that still runs: %+v", reply)
	}
	release()
	requireOwnerStopAccepted(t, f)
}

// A failed first preparation is kept for the caller that waits for it. Until
// its reply is known to be written, a stop could lose the only copy.
func TestOwnerStopRefusesAnUndeliveredInitialFailure(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{ensure: func(context.Context, Operation, infralaunch.LaunchContext, infraobservation.DaemonStartGuard, DaemonWaitOwner) (infradisposition.Disposition, error) {
		return infradisposition.Disposition{}, errors.New("initial preparation failed")
	}}, ownerServerFixtureSelection{deadline: time.Now().Add(time.Hour)}) // Past its deadline the result is no longer kept.
	if _, err := f.server.prepareInitial(t.Context()); err == nil {
		t.Fatal("fixture initial preparation unexpectedly passed")
	}
	release := holdAnsweredConnections(t, f)
	f.start()
	request := f.request(t, ownerframe.OwnerEnsureOwn)
	request.InitialResultFor = request.Owner
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, request); err != nil {
		t.Fatal(err)
	}
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerFault {
		t.Fatalf("initial failure was not replayed: %+v", reply)
	}
	if reply := stopServerFixture(t, f); reply.Code != ownerframe.OwnerStopBusy {
		t.Fatalf("stop ignored an initial failure that is not delivered: %+v", reply)
	}
	release()
	requireOwnerStopAccepted(t, f)
}

func requireOwnerStopAccepted(t *testing.T, f *ownerServerFixture) {
	t.Helper()
	for deadline := time.Now().Add(hanglimit.Duration); ; time.Sleep(time.Millisecond) {
		if reply := stopServerFixture(t, f); reply.Code == ownerframe.OwnerStopAccepted {
			return
		} else if reply.Code != ownerframe.OwnerStopBusy || time.Now().After(deadline) {
			t.Fatalf("settled resident refused stop: %+v", reply)
		}
	}
}

// Answered connections keep their place, so callers that never read a reply
// cannot raise the number of open operation connections past the limit.
func TestAnsweredOperationsKeepTheirCapacity(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if _, err := f.server.prepareInitial(t.Context()); err != nil {
		t.Fatal(err)
	}
	release := holdAnsweredConnections(t, f)
	f.start()
	for range workslots.OperationLimit {
		if reply := answeredOwnerRequest(t, f); reply.Code != ownerframe.OwnerOK {
			t.Fatalf("operation within capacity refused: %+v", reply)
		}
	}
	if err := f.server.registerInitial(); !errors.Is(err, workslots.ErrBusy) {
		t.Fatalf("initial work ignored answered connections: %v", err)
	}
	if reply := answeredOwnerRequest(t, f); reply.Code != ownerframe.OwnerBusy {
		t.Fatalf("answered connections gave up their capacity: %+v", reply)
	}
	release()
	for deadline := time.Now().Add(hanglimit.Duration); ; time.Sleep(time.Millisecond) {
		if reply := answeredOwnerRequest(t, f); reply.Code == ownerframe.OwnerOK {
			return
		} else if reply.Code != ownerframe.OwnerBusy || time.Now().After(deadline) {
			t.Fatalf("finished connections kept their capacity: %+v", reply)
		}
	}
}
