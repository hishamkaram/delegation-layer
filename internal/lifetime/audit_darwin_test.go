//go:build darwin

package lifetime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/orphan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/pidfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestDarwinSignalRejectsUniqueIDMismatchWithoutMutation(t *testing.T) {
	ref, err := launchidentity.NewLaunchRef(42, incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 7), 42)
	if err != nil {
		t.Fatal(err)
	}
	sends := 0
	present, err := signalDarwinProcessWith(
		context.Background(),
		ref,
		syscall.SIGTERM,
		func(int) (bool, darwinproc.Identity, error) {
			return true, darwinproc.Identity{
				StartToken: incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 8),
				UniqueID:   8,
				PIDVersion: 11,
			}, nil
		},
		func(int, int32, syscall.Signal) error {
			sends++
			return nil
		},
	)
	if err != nil || present {
		t.Fatalf("uniqueid mismatch result = (%t, %v), want false/nil", present, err)
	}
	if sends != 0 {
		t.Fatalf("audit-token sends = %d, want 0", sends)
	}
}

func TestDarwinSignalRefreshesStalePIDVersion(t *testing.T) {
	ref, err := launchidentity.NewLaunchRef(42, incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 7), 42)
	if err != nil {
		t.Fatal(err)
	}
	identity := incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 7)
	versions := []int32{11, 12}
	sends := make([]int32, 0, 2)
	present, err := signalDarwinProcessWith(
		context.Background(),
		ref,
		syscall.SIGTERM,
		func(int) (bool, darwinproc.Identity, error) {
			version := versions[0]
			versions = versions[1:]
			return true, darwinproc.Identity{StartToken: identity, UniqueID: 7, PIDVersion: version}, nil
		},
		func(_ int, pidVersion int32, _ syscall.Signal) error {
			sends = append(sends, pidVersion)
			if len(sends) == 1 {
				return unix.ESRCH
			}
			return nil
		},
	)
	if err != nil || !present {
		t.Fatalf("stale pidversion result = (%t, %v), want true/nil", present, err)
	}
	if len(sends) != 2 || sends[0] != 11 || sends[1] != 12 {
		t.Fatalf("pidversions sent = %#v, want [11 12]", sends)
	}
}

func TestDarwinSignalTreatsESRCHAfterPIDReuseAsAbsent(t *testing.T) {
	ref, err := launchidentity.NewLaunchRef(42, incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 7), 42)
	if err != nil {
		t.Fatal(err)
	}
	identities := []darwinproc.Identity{
		{StartToken: ref.StartToken(), UniqueID: 7, PIDVersion: 11},
		{StartToken: incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 8), UniqueID: 8, PIDVersion: 12},
	}
	sends := 0
	present, err := signalDarwinProcessWith(
		context.Background(),
		ref,
		syscall.SIGKILL,
		func(int) (bool, darwinproc.Identity, error) {
			identity := identities[0]
			identities = identities[1:]
			return true, identity, nil
		},
		func(int, int32, syscall.Signal) error {
			sends++
			return unix.ESRCH
		},
	)
	if err != nil || present {
		t.Fatalf("PID reuse result = (%t, %v), want false/nil", present, err)
	}
	if sends != 1 {
		t.Fatalf("audit-token sends = %d, want 1", sends)
	}
}

func TestDarwinSignalTargetsEachVerifiedPIDWithoutNumericFallback(t *testing.T) {
	first, err := launchidentity.NewLaunchRef(42, incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 20}, 7), 42)
	if err != nil {
		t.Fatal(err)
	}
	second, err := launchidentity.NewLaunchRef(43, incarnation.DarwinLaunch(unix.Timeval{Sec: 10, Usec: 21}, 8), 42)
	if err != nil {
		t.Fatal(err)
	}
	observed := map[int]darwinproc.Identity{
		42: {StartToken: first.StartToken(), UniqueID: 7, PIDVersion: 11},
		43: {StartToken: second.StartToken(), UniqueID: 8, PIDVersion: 12},
	}
	signaled := make([]int, 0, 2)
	err = signalDarwinProcessGroupWith(
		context.Background(),
		42,
		[]launchidentity.LaunchRef{first, second},
		syscall.SIGTERM,
		func(pid int) (bool, darwinproc.Identity, error) {
			return true, observed[pid], nil
		},
		func(pid int, _ int32, _ syscall.Signal) error {
			signaled = append(signaled, pid)
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(signaled) != 2 || signaled[0] != 42 || signaled[1] != 43 {
		t.Fatalf("audit-token target PIDs = %#v, want [42 43]", signaled)
	}
}

func TestDarwinLegacyTimestampTokenRemainsCompatible(t *testing.T) {
	if !incarnation.Matches("darwin-v2:10:20:7", "darwin:10:20") {
		t.Fatal("v2 identity did not match checked legacy timestamp token")
	}
	if incarnation.Matches("darwin-v2:10:21:7", "darwin:10:20") {
		t.Fatal("different legacy timestamp was accepted")
	}
	if incarnation.Matches("darwin-v2:10:20:not-a-number", "darwin:10:20") {
		t.Fatal("malformed v2 identity was accepted as legacy")
	}
}

func TestDarwinProcessScopeCleansNestedSessionAndPreservesUnrelatedProcess(t *testing.T) {
	if runDarwinNestedSessionHelperMode(t) {
		return
	}
	fixture := startDarwinNestedSessionFixture(t)

	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if err := fixture.scope.Terminate(ctx, []launchidentity.LaunchRef{fixture.root.ref}); err != nil {
		t.Fatalf("nested-session Terminate: %v", err)
	}
	acceptDarwinTestCommandExit(t, "wait nested-session root", fixture.root.wait(t))
	assertDarwinProcessAbsent(t, fixture.root.ref.PID(), "nested-session root")
	assertDarwinProcessAbsent(t, fixture.child.PID(), "nested-session child")
	assertDarwinProcessPresent(t, fixture.unrelated, "unrelated same-user process did not survive process-scope termination")
}

const (
	darwinNestedPIDFile = "DELEGATE_DARWIN_NESTED_PID_FILE"
	// The child cannot self-exit within the successful observation window.
	orphanBackstop = 30 * time.Second
)

func TestDarwinProcessScopeCleansReparentedSession(t *testing.T) {
	if runDarwinOrphanSessionHelperMode(t) {
		return
	}
	started := time.Now()
	fixture := startDarwinOrphanSessionFixture(t)
	if waitErr := fixture.root.wait(t); waitErr != nil {
		t.Fatalf("orphan root helper: %v", waitErr)
	}
	assertDarwinProcessAbsent(t, fixture.root.ref.PID(), "root after Wait")
	empty, err := fixture.scope.Empty([]launchidentity.LaunchRef{fixture.root.ref})
	if err != nil {
		t.Fatal(err)
	}
	if empty {
		t.Fatal("marked reparented child was not retained by the process scope")
	}

	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if err = fixture.scope.Terminate(ctx, []launchidentity.LaunchRef{fixture.root.ref}); err != nil {
		t.Fatalf("reparented-session Terminate: %v", err)
	}
	assertDarwinProcessAbsent(t, fixture.child.PID(), "reparented child")
	if time.Since(started) >= orphanBackstop {
		t.Fatal("cannot credit scope termination after the child backstop")
	}
}

// darwinTestCommand owns the fixture command's single Wait; its scope owns termination.
type darwinTestCommand struct {
	cmd      *exec.Cmd
	scope    *Scope
	ref      launchidentity.LaunchRef
	retained []launchidentity.LaunchRef
	waited   bool
}

type darwinNestedSessionFixture struct {
	scope     *Scope
	root      *darwinTestCommand
	child     launchidentity.LaunchRef
	unrelated processidentity.ProcessRef
}

type darwinOrphanSessionFixture struct {
	scope *Scope
	root  *darwinTestCommand
	child launchidentity.LaunchRef
}

func assertDarwinCommandStartsPrivateSession(t *testing.T, scope *Scope, cmd *exec.Cmd) {
	t.Helper()
	command := startConfiguredDarwinTestCommand(t, scope, cmd)
	sessionID, err := syscall.Getsid(command.ref.PID())
	if err != nil {
		t.Fatal(err)
	}
	if command.ref.PGID() != command.ref.PID() || sessionID != command.ref.PID() {
		t.Fatalf(
			"provider session = PID %d PGID %d SID %d, want a private session",
			command.ref.PID(),
			command.ref.PGID(),
			sessionID,
		)
	}
	terminateDarwinTestScope(t, scope, []launchidentity.LaunchRef{command.ref}, "private-session command")
	acceptDarwinTestCommandExit(t, "wait private-session command", command.wait(t))
}

func runDarwinNestedSessionHelperMode(t *testing.T) bool {
	t.Helper()
	switch os.Getenv(orphan.DarwinMode) {
	case "root":
		runDarwinNestedRootHelper(t)
	case "child":
		runDarwinTermResistantHelper()
	default:
		return false
	}
	return true
}

func runDarwinOrphanSessionHelperMode(t *testing.T) bool {
	t.Helper()
	switch os.Getenv(orphan.DarwinMode) {
	case "orphan-root":
		runDarwinOrphanRootHelper(t)
	case "orphan-child":
		signal.Ignore(syscall.SIGTERM)
		pidFile := os.Getenv(darwinNestedPIDFile)
		if pidFile == "" {
			t.Fatal("missing orphan receipt path")
		}
		if err := pidfixture.Publish(pidFile+".resistant", os.Getpid()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(orphanBackstop)
		t.Fatal("reparented child reached its finite backstop")
	default:
		return false
	}
	return true
}

func runDarwinTermResistantHelper() {
	signal.Ignore(syscall.SIGTERM)
	for {
		time.Sleep(time.Hour)
	}
}

func startDarwinNestedSessionFixture(t *testing.T) darwinNestedSessionFixture {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "nested.pid")
	scope := openDarwinTestScope(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDarwinProcessScopeCleansNestedSessionAndPreservesUnrelatedProcess$")
	cmd.Env = append(os.Environ(), orphan.DarwinMode+"=root", darwinNestedPIDFile+"="+pidFile)
	root := startDarwinScopedTestCommand(t, scope, cmd)
	child := observeDarwinNestedSession(t, pidFile, root.ref)
	root.retained = append(root.retained, child)
	registerDarwinScopeProcessCleanup(t, scope, []launchidentity.LaunchRef{root.ref, child}, "nested-session scope")

	return darwinNestedSessionFixture{
		scope:     scope,
		root:      root,
		child:     child,
		unrelated: startDarwinUnrelatedProcess(t),
	}
}

func startDarwinOrphanSessionFixture(t *testing.T) darwinOrphanSessionFixture {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "orphan.pid")
	scope := openDarwinTestScope(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDarwinProcessScopeCleansReparentedSession$")
	cmd.Env = append(os.Environ(), orphan.DarwinMode+"=orphan-root", darwinNestedPIDFile+"="+pidFile)
	root := startDarwinScopedTestCommand(t, scope, cmd)
	child := observeDarwinPublishedProcess(t, pidFile)
	root.retained = append(root.retained, child)
	registerDarwinScopeProcessCleanup(t, scope, []launchidentity.LaunchRef{root.ref, child}, "reparented-session scope")

	return darwinOrphanSessionFixture{scope: scope, root: root, child: child}
}

func openDarwinTestScope(t *testing.T) *Scope {
	t.Helper()
	scope, err := Open(testProcessGroupRef(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = scope.BindOwnerProcess(); err != nil {
		cleanupProcessGroupTestScope(t, scope)
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })
	return scope
}

func startDarwinScopedTestCommand(t *testing.T, scope *Scope, cmd *exec.Cmd) *darwinTestCommand {
	t.Helper()
	if err := scope.Configure(cmd); err != nil {
		t.Fatal(err)
	}
	return startConfiguredDarwinTestCommand(t, scope, cmd)
}

func startConfiguredDarwinTestCommand(t *testing.T, scope *Scope, cmd *exec.Cmd) *darwinTestCommand {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	command := &darwinTestCommand{cmd: cmd, scope: scope}
	t.Cleanup(func() { command.cleanup(t) })
	ref, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	command.ref = ref
	return command
}

func (c *darwinTestCommand) wait(t *testing.T) error {
	t.Helper()
	if c.waited {
		t.Fatal("Darwin test command Wait called more than once")
	}
	err := c.cmd.Wait()
	c.waited = true
	return err
}

func (c *darwinTestCommand) cleanup(t *testing.T) {
	t.Helper()
	if c.waited {
		return
	}
	refs := append([]launchidentity.LaunchRef(nil), c.retained...)
	if c.ref.PID() > 0 {
		refs = append([]launchidentity.LaunchRef{c.ref}, refs...)
	}
	terminateDarwinTestScope(t, c.scope, refs, "test command cleanup")
	acceptDarwinTestCommandExit(t, "wait test command cleanup", c.wait(t))
}

func startDarwinUnrelatedProcess(t *testing.T) processidentity.ProcessRef {
	t.Helper()
	scope := openDarwinTestScope(t)
	command := startDarwinScopedTestCommand(t, scope, exec.Command("sleep", "60"))
	ref, err := processidentity.NewProcessRef(command.ref.PID(), command.ref.StartToken())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		present, presentErr := processwatch.ProcessPresent(ref)
		if presentErr != nil {
			t.Errorf("observe unrelated cleanup process: %v", presentErr)
		} else if !present {
			t.Error("unrelated same-user process was killed before test cleanup")
		}
	})
	return ref
}

func observeDarwinNestedSession(t *testing.T, pidFile string, root launchidentity.LaunchRef) launchidentity.LaunchRef {
	t.Helper()
	child := observeDarwinPublishedProcess(t, pidFile)
	sessionID, err := syscall.Getsid(child.PID())
	if err != nil {
		t.Fatal(err)
	}
	if child.PGID() != child.PID() || sessionID != child.PID() || child.PGID() == root.PGID() {
		t.Fatalf(
			"nested child scope = PID %d PGID %d SID %d, root PGID %d",
			child.PID(),
			child.PGID(),
			sessionID,
			root.PGID(),
		)
	}
	return child
}

func observeDarwinPublishedProcess(t *testing.T, pidFile string) launchidentity.LaunchRef {
	t.Helper()
	pid := pidfixture.Wait(t, pidFile)
	return observeDarwinStartedCommand(t, pid)
}

func observeDarwinStartedCommand(t *testing.T, pid int) launchidentity.LaunchRef {
	t.Helper()
	present, token, err := hostprocess.Started(pid)
	if err != nil || !present {
		t.Fatalf("observe Darwin test process PID %d: present=%t err=%v", pid, present, err)
	}
	pgid, err := processGroupID(pid)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := launchidentity.NewLaunchRef(pid, token, pgid)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func assertDarwinProcessAbsent(t *testing.T, pid int, label string) {
	t.Helper()
	present, _, err := hostprocess.Live(pid)
	if err != nil {
		t.Fatal(err)
	}
	if present {
		t.Fatalf("%s PID %d survived termination", label, pid)
	}
}

func assertDarwinProcessPresent(t *testing.T, ref processidentity.ProcessRef, message string) {
	t.Helper()
	present, err := processwatch.ProcessPresent(ref)
	if err != nil {
		t.Fatal(err)
	}
	if !present {
		t.Fatal(message)
	}
}

func registerDarwinScopeProcessCleanup(t *testing.T, scope *Scope, refs []launchidentity.LaunchRef, label string) {
	t.Helper()
	t.Cleanup(func() { terminateDarwinTestScope(t, scope, refs, label) })
}

func terminateDarwinTestScope(t *testing.T, scope *Scope, refs []launchidentity.LaunchRef, label string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if err := scope.Terminate(ctx, refs); err != nil {
		t.Errorf("terminate %s: %v", label, err)
		for _, ref := range refs {
			killVerifiedTestProcess(t, ref)
		}
	}
}

func startDarwinIndependentTestCommand(t *testing.T, cmd *exec.Cmd) launchidentity.LaunchRef {
	t.Helper()
	if err := lifetimesession.ConfigureIndependentSession(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return observeDarwinStartedCommand(t, cmd.Process.Pid)
}

func runDarwinNestedRootHelper(t *testing.T) {
	pidFile := os.Getenv(darwinNestedPIDFile)
	if pidFile == "" {
		t.Fatal("nested PID file is empty")
	}
	child := exec.Command(os.Args[0], "-test.run=^TestDarwinProcessScopeCleansNestedSessionAndPreservesUnrelatedProcess$")
	child.Env = append(os.Environ(), orphan.DarwinMode+"=child")
	childRef := startDarwinIndependentTestCommand(t, child)
	if err := pidfixture.Publish(pidFile, child.Process.Pid); err != nil {
		killVerifiedTestProcess(t, childRef)
		acceptDarwinTestCommandExit(t, "wait nested child after failed PID publication", child.Wait())
		t.Fatal(err)
	}
	// The parent scope escalates this TERM-resistant child to KILL. Its wait
	// error is therefore expected when cleanup reaches the nested session.
	if waitErr := child.Wait(); waitErr == nil {
		t.Fatal("nested child exited successfully; want signal termination")
	} else {
		acceptDarwinTestCommandExit(t, "wait terminated nested child", waitErr)
	}
}

func runDarwinOrphanRootHelper(t *testing.T) {
	pidFile := os.Getenv(darwinNestedPIDFile)
	if pidFile == "" {
		t.Fatal("orphan PID file is empty")
	}
	pid, launchErr := orphan.DarwinSession()
	if pid == 0 {
		t.Fatalf("orphan start failed: %v", launchErr)
	}
	childRef := observeDarwinStartedCommand(t, pid)
	if ready := pidfixture.Wait(t, pidFile+".resistant"); ready != pid {
		t.Fatalf("unexpected resistant child pid=%d; want %d", ready, pid)
	}
	if err := errors.Join(launchErr, pidfixture.Publish(pidFile, pid)); err != nil {
		// A failed receipt cannot grant cleanup authority to the caller.
		// Observe the exact descendant until its finite fallback, without
		// attempting a second launch or sending it a signal.
		ref, identityErr := processidentity.NewProcessRef(childRef.PID(), childRef.StartToken())
		if identityErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), orphanBackstop+5*time.Second)
			defer cancel()
			identityErr = processwatch.WaitProcessAbsent(ctx, ref)
		}
		t.Fatal(errors.Join(err, identityErr))
	}
}

func acceptDarwinTestCommandExit(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Errorf("%s: %v", label, err)
	}
}

func killVerifiedTestProcess(t *testing.T, ref launchidentity.LaunchRef) {
	t.Helper()
	present, identity, err := darwinproc.Reader(darwinproc.Native).Info(ref.PID())
	if err != nil {
		t.Logf("observe cleanup PID %d: %v", ref.PID(), err)
		return
	}
	if !present || !incarnation.Matches(identity.StartToken, ref.StartToken()) {
		return
	}
	if _, err = signalDarwinProcessWith(context.Background(), ref, syscall.SIGKILL, darwinproc.Reader(darwinproc.Native).Info, signalDarwinProcess); err != nil && !errors.Is(err, errProcessNoSuchEntity) {
		t.Logf("kill cleanup PID %d: %v", ref.PID(), err)
	}
}
