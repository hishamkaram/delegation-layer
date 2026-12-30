//go:build darwin

package lifetime

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/pinref"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/pinwire"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestDarwinProcessGroupRegistrationUsesPlanAndPrivateSession(t *testing.T) {
	plan := lifetimeplan.ProcessGroup("root", "task", "darwin-session-registration")
	scope, err := CreatePrepared(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })

	ref := scope.Reference()
	if ref.Identifier() != plan.Identifier() {
		t.Fatalf("registered Darwin scope identifier = %q, want plan %q", ref.Identifier(), plan.Identifier())
	}
	reopened, err := OpenRegistered(plan, ref)
	if err != nil {
		t.Fatalf("OpenRegistered session scope: %v", err)
	}
	t.Cleanup(func() {
		if releaseErr := reopened.Release(); releaseErr != nil {
			t.Errorf("reopened scope Release: %v", releaseErr)
		}
	})
	cmd := exec.Command("sleep", "60")
	if err = reopened.Configure(cmd); err != nil {
		t.Fatalf("Configure through pinned registration: %v", err)
	}
	implementation, ok := reopened.impl.(*processGroupScope)
	if !ok {
		t.Fatal("reopened scope is not a process-group scope")
	}
	if implementation.pin != nil {
		t.Fatal("new Darwin scope retained a process-group pin")
	}
	assertDarwinCommandStartsPrivateSession(t, scope, cmd)
}

func TestProcessGroupObservesStartedZombieBeforeWait(t *testing.T) {
	scope, command := commandForProcessGroup(t, "exit 0")
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			if err := command.Wait(); err != nil {
				t.Errorf("cleanup Wait: %v", err)
			}
		}
	})
	waitForDarwinZombie(t, command.Process.Pid)
	assertDarwinZombieRawGroup(t, command.Process.Pid)

	standalone, err := processwatch.ObserveStartedProcess(command.Process.Pid)
	if err != nil {
		t.Fatalf("ObserveStartedProcess zombie: %v", err)
	}
	launch, err := scope.ObserveStarted(command.Process.Pid)
	if err != nil {
		t.Fatalf("ObserveStarted zombie: %v", err)
	}
	if launch.PID() != command.Process.Pid || launch.StartToken() == "" || launch.PGID() != command.Process.Pid {
		t.Fatalf("ObserveStarted zombie returned %#v", launch)
	}
	process, err := processidentity.NewProcessRef(launch.PID(), launch.StartToken())
	if err != nil {
		t.Fatal(err)
	}
	same, err := processidentity.SameProcess(standalone, process)
	if err != nil || !same {
		t.Fatalf("standalone and scoped zombie identities differ: %v", err)
	}
	waitErr := command.Wait()
	waited = true
	if waitErr != nil {
		t.Fatal(waitErr)
	}
}

func assertDarwinZombieRawGroup(t *testing.T, pid int) {
	t.Helper()
	group, groupErr := processGroupID(pid)
	if groupErr == nil {
		if group != pid {
			t.Fatalf("raw zombie Getpgid returned group %d, want owned PID %d", group, pid)
		}
		t.Log("raw owned-zombie Getpgid: exact_pid")
	} else {
		if !errors.Is(groupErr, syscall.ESRCH) {
			t.Fatalf("raw zombie Getpgid: %v", groupErr)
		}
		t.Log("raw owned-zombie Getpgid: esrch")
	}
}

func waitForDarwinZombie(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(hanglimit.Duration)
	for {
		process, err := darwinproc.Kinfo(pid)
		if err != nil {
			t.Fatalf("read owned child kinfo: %v", err)
		}
		if process != nil {
			if process.Proc.P_pid != int32(pid) || process.Eproc.Ppid != int32(os.Getpid()) {
				t.Fatal("owned unreaped child kinfo changed identity or parent")
			}
			if process.Proc.P_stat == 5 { // Darwin SZOMB, before the caller's sole Wait.
				return
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatal("owned child did not become a zombie before Wait")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDarwinProcessGroupRejectsNumericSignalAuthority(t *testing.T) {
	if err := signalProcessGroup(4343, syscall.SIGTERM); !errors.Is(err, scopeerr.ErrUnsupported) {
		t.Fatalf("numeric process-group signal error = %v, want ErrUnsupported", err)
	}
}

func TestDarwinProcessGroupAllowsVerifiedNestedSignalTargets(t *testing.T) {
	ref, err := processidentity.NewProcessRef(4242, "darwin:1:1")
	if err != nil {
		t.Fatal(err)
	}
	if err := validateProcessGroupSignalTargets(&processGroupScope{}, map[int][]launchidentity.LaunchRef{4343: nil}); err != nil {
		t.Fatalf("nested target validation = %v, want nil", err)
	}
	if ref.PID() == 0 {
		t.Fatal("test identity was not constructed")
	}
}

func TestDarwinProcessGroupPinReferenceRejectsChangedPlan(t *testing.T) {
	ref, err := processidentity.NewProcessRef(4242, "darwin:1:1")
	if err != nil {
		t.Fatal(err)
	}
	pin := &darwinProcessGroupPin{
		ref: ref, address: "127.0.0.1:4242",
		token: strings.Repeat("a", 64),
	}
	first := lifetimeplan.ProcessGroup("root", "task", "first")
	second := lifetimeplan.ProcessGroup("root", "task", "second")
	identifier := pinref.Encode(first.Identifier(), pinref.Identity{PID: pin.ref.PID(), StartToken: pin.ref.StartToken(), Address: pin.address, Token: pin.token})
	base, _, err := pinref.Decode(identifier)
	if err != nil || base != first.Identifier() {
		t.Fatalf("pin reference round trip = (%q, %v)", base, err)
	}
	dynamic, err := NewRef(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, identifier)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = OpenRegistered(second, dynamic); err == nil {
		t.Fatal("OpenRegistered accepted a Darwin pin from another plan")
	}
}

func TestDarwinProcessGroupPinRequestCancellationClosesConnectedSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	assertDarwinProcessGroupPinRequestInterrupted(t, ctx, cancel, context.Canceled)
}

func TestDarwinProcessGroupPinRequestDeadlineClosesConnectedSocket(t *testing.T) {
	ctx, cancel := deadlinefixture.NewControllableDeadlineContext(context.Background(), hanglimit.Duration)
	t.Cleanup(cancel)
	assertDarwinProcessGroupPinRequestInterrupted(t, ctx, ctx.Expire, context.DeadlineExceeded)
}

func assertDarwinProcessGroupPinRequestInterrupted(
	t *testing.T,
	ctx context.Context,
	interrupt func(),
	want error,
) {
	t.Helper()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Errorf("close test listener: %v", closeErr)
		}
	})
	ref, err := processidentity.NewProcessRef(4242, "darwin:1:1")
	if err != nil {
		t.Fatal(err)
	}
	pin := &darwinProcessGroupPin{
		ref: ref, address: listener.Addr().String(), token: strings.Repeat("a", 64),
	}
	requestDone := make(chan error, 1)
	go func() { requestDone <- pin.requestUnchecked(ctx, pinwire.Probe) }()

	connection, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := connection.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Errorf("close accepted test connection: %v", closeErr)
		}
	})
	if err = connection.SetReadDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	if _, err = bufio.NewReader(connection).ReadString('\n'); err != nil {
		t.Fatalf("read pin request: %v", err)
	}
	if err = ctx.Err(); err != nil {
		t.Fatalf("request context ended before the connected-socket assertion: %v", err)
	}
	interrupt()
	select {
	case requestErr := <-requestDone:
		if !errors.Is(requestErr, want) {
			t.Fatalf("interrupted pin request error = %v, want %v", requestErr, want)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("canceled pin request did not release the connected socket")
	}
}
