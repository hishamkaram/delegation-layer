//go:build linux || darwin

package pueue

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/stimulus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/daemonfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const (
	privateDaemonHelperMode = "PUEUE_PRIVATE_DAEMON_HELPER_MODE"
	privateDaemonMarker     = "PUEUE_PRIVATE_DAEMON_MARKER"
	privateDaemonReady      = "PUEUE_PRIVATE_DAEMON_READY"
	privateDaemonRelease    = "PUEUE_PRIVATE_DAEMON_RELEASE"
	privateDaemonClosed     = "PUEUE_PRIVATE_DAEMON_CLOSED"
)

// The parent owns the ancestor until launcher Wait and daemon closure are proven.
// Limit probes retain daemon Wait. A deliberately killed launcher transfers its
// orphan to the OS reaper; only canonical incarnation absence is claimed there.
type privateDaemonTestFixture struct {
	base    string
	command *exec.Cmd
	joined  bool
	daemon  processid.Identity
}

func newPrivateDaemonTestFixture(t *testing.T) *privateDaemonTestFixture {
	t.Helper()
	dir, permitRemoval := fixturepath.Retained(t, "private-daemon-")
	fixture := &privateDaemonTestFixture{base: dir.Path()}
	t.Cleanup(func() { fixture.cleanup(t, permitRemoval) })
	return fixture
}

func (fixture *privateDaemonTestFixture) cleanup(t *testing.T, permitRemoval func()) {
	t.Helper()
	if fixture.command != nil && fixture.command.Process != nil {
		if !fixture.joined {
			t.Errorf("helper Wait unresolved; retaining fixture %s", fixture.base)
			return
		}
		if closureErr := fixture.daemonClosure(); closureErr != nil {
			t.Errorf("daemon closure unresolved; retaining fixture %s: %v", fixture.base, closureErr)
			return
		}
	}
	permitRemoval()
}

func (fixture *privateDaemonTestFixture) daemonClosure() error {
	if fixture.daemon.PID != 0 {
		return waitPrivateDaemonTestUnavailable(fixture.daemon, hanglimit.Duration)
	}
	_, err := os.Stat(filepath.Join(fixture.base, "daemon-closed"))
	return err
}

// A killed immediate parent cannot retain its Wait goroutine. Its OS adopter
// owns reaping; this canonical observation proves only this incarnation inactive.
func waitPrivateDaemonTestUnavailable(identity processid.Identity, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &Client{}
	for {
		unavailable, err := client.privateProcessUnavailable(identity)
		if err != nil || unavailable {
			return err
		}
		if !time.Now().Before(deadline) {
			return context.DeadlineExceeded
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type privateDaemonHelperWait struct{ done <-chan struct{} }

func (owned *privateDaemonHelperWait) cleanup(t *testing.T) {
	t.Helper()
	if owned.done == nil {
		return
	}
	if gate := os.Getenv(privateDaemonRelease); gate != "" {
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	select {
	case <-owned.done:
	case <-time.After(hanglimit.Duration):
		t.Error("daemon Wait did not finish during helper cleanup")
		return
	}
	if err := os.WriteFile(os.Getenv(privateDaemonClosed), nil, 0o600); err != nil {
		t.Error(err)
	}
}

func TestPrivateDaemonLaunchHelper(t *testing.T) {
	mode := os.Getenv(privateDaemonHelperMode)
	if mode == "" {
		return
	}
	base := os.Getenv("PUEUE_PRIVATE_DAEMON_BASE")
	executable := os.Getenv("PUEUE_PRIVATE_DAEMON_EXECUTABLE")
	config := os.Getenv("PUEUE_PRIVATE_DAEMON_CONFIG")
	childMode := os.Getenv("PUEUE_PRIVATE_DAEMON_CHILD_MODE")
	if base == "" || executable == "" || config == "" || childMode == "" {
		t.Fatal("private daemon helper environment is incomplete")
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	if expected := os.Getenv("PUEUE_PRIVATE_DAEMON_EXPECTED_LIMIT"); expected != "" {
		if err := os.WriteFile(expected, []byte(strconv.FormatUint(limit.Cur, 10)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	environment := daemonfixture.WithMode(os.Environ(), privateDaemonHelperMode, childMode)
	owned := &privateDaemonHelperWait{}
	t.Cleanup(func() { owned.cleanup(t) })
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, Environment: environment,
		DaemonWaitOwner: daemonWaitOwnerFunc(func(_ string, _ int, done <-chan struct{}) error {
			owned.done = done
			return nil
		}),
	}
	if err := startDaemon(t.Context(), base, executable, config, base, options); err != nil {
		t.Fatal(err)
	}
	daemonfixture.WaitForMarker(t, os.Getenv(privateDaemonMarker), hanglimit.Duration)
	if mode == "session-launcher" {
		select {
		case <-owned.done:
			t.Fatal("daemon exited before the caller group interruption")
		default:
		}
		if err := os.WriteFile(os.Getenv(privateDaemonReady), []byte("ready\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		awaitCallerInterruption(t, owned.done)
		return
	}

	select {
	case <-owned.done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("daemon did not reach its actual Wait completion")
	}
}

// Only this independently launched session leader reads the trigger. The
// parent closes its writer on every exit, including failed readiness checks.
func awaitCallerInterruption(t *testing.T, daemonDone <-chan struct{}) {
	t.Helper()
	finished := make(chan error, 1)
	go func() { finished <- stimulus.Await(os.Stdin) }()
	select {
	case err := <-finished:
		t.Fatalf("launcher survived the interruption request: %v", err)
	case <-daemonDone:
		t.Error("daemon exited before the caller group interruption")
	case <-time.After(hanglimit.Duration):
		t.Error("caller did not receive its interruption in time")
	}
	// Reap the sole reader even on early daemon completion. Await also bounds
	// its wait if the launching test disappears.
	if err := <-finished; err != nil {
		t.Error(err)
	}
}

func TestPrivateDaemonInheritsAvailableDescriptorLimit(t *testing.T) {
	fixture := newPrivateDaemonTestFixture(t)
	base := fixture.base
	actual := filepath.Join(base, "daemon-limit")
	expected := filepath.Join(base, "delegate-limit")
	script := daemonfixture.DescriptorProbe(t, base)
	config := daemonfixture.Config(t, base)
	command := exec.Command("/bin/sh", "-c", `ulimit -S -n 256; exec "$1" -test.run '^TestPrivateDaemonLaunchHelper$'`, "sh", os.Args[0])
	fixture.command = command
	command.Env = append(
		os.Environ(),
		privateDaemonHelperMode+"=limit-launcher",
		"PUEUE_PRIVATE_DAEMON_CHILD_MODE=limit-child",
		"PUEUE_PRIVATE_DAEMON_BASE="+base,
		"PUEUE_PRIVATE_DAEMON_EXECUTABLE="+script,
		"PUEUE_PRIVATE_DAEMON_CONFIG="+config,
		"PUEUE_PRIVATE_DAEMON_EXPECTED_LIMIT="+expected,
		privateDaemonMarker+"="+actual,
		privateDaemonClosed+"="+filepath.Join(base, "daemon-closed"),
	)
	output, runErr := command.CombinedOutput()
	fixture.joined = true
	if runErr != nil {
		t.Fatalf("descriptor-limit helper failed: %v: %s", runErr, output)
	}
	want := strings.TrimSpace(daemonfixture.ReadMarker(t, expected))
	got := strings.TrimSpace(daemonfixture.ReadMarker(t, actual))
	if want == "256" {
		t.Fatal("Go runtime did not raise the helper descriptor limit above its startup value")
	}
	if got != want {
		t.Fatalf("private daemon descriptor limit=%s, want Delegate limit %s", got, want)
	}
}

type privateDaemonCallerWait struct {
	done    chan struct{}
	err     error
	trigger *os.File
}

func (caller *privateDaemonCallerWait) closeTrigger() error {
	if caller.trigger == nil {
		return nil
	}
	trigger := caller.trigger
	caller.trigger = nil
	return trigger.Close()
}

func (fixture *privateDaemonTestFixture) startCaller(t *testing.T, release string) *privateDaemonCallerWait {
	t.Helper()
	if err := lifetimesession.ConfigureIndependentSession(fixture.command); err != nil {
		t.Fatal(err)
	}
	input, trigger, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fixture.command.Stdin = input
	caller := &privateDaemonCallerWait{done: make(chan struct{}), trigger: trigger}
	if err = fixture.command.Start(); err != nil {
		t.Fatal(errors.Join(err, input.Close(), caller.closeTrigger()))
	}
	go func() {
		caller.err = fixture.command.Wait()
		close(caller.done)
	}()
	t.Cleanup(func() {
		if closeErr := caller.closeTrigger(); closeErr != nil {
			t.Error(closeErr)
		}
		if writeErr := os.WriteFile(release, nil, 0o600); writeErr != nil {
			t.Error(writeErr)
		}
		select {
		case <-caller.done:
			fixture.joined = true
		case <-time.After(hanglimit.Duration):
			t.Errorf("caller helper did not join; retaining fixture %s", fixture.base)
		}
	})
	if err = input.Close(); err != nil {
		t.Fatal(err)
	}
	return caller
}

func TestPrivateDaemonSurvivesCallerGroupInterruption(t *testing.T) {
	fixture := newPrivateDaemonTestFixture(t)
	base := fixture.base
	pidMarker := filepath.Join(base, "daemon-pid")
	ready := filepath.Join(base, "launcher-ready")
	survived := filepath.Join(base, "daemon-survived")
	release := filepath.Join(base, "daemon-release")
	script := daemonfixture.SessionProbe(t, base)
	config := daemonfixture.Config(t, base)
	command := exec.Command(os.Args[0], "-test.run", "^TestPrivateDaemonLaunchHelper$")
	fixture.command = command
	command.Env = append(
		os.Environ(),
		privateDaemonHelperMode+"=session-launcher",
		"PUEUE_PRIVATE_DAEMON_CHILD_MODE=session-child",
		"PUEUE_PRIVATE_DAEMON_BASE="+base,
		"PUEUE_PRIVATE_DAEMON_EXECUTABLE="+script,
		"PUEUE_PRIVATE_DAEMON_CONFIG="+config,
		privateDaemonMarker+"="+pidMarker,
		privateDaemonReady+"="+ready,
		privateDaemonRelease+"="+release,
		privateDaemonClosed+"="+filepath.Join(base, "daemon-closed"),
		"PUEUE_PRIVATE_DAEMON_SURVIVED="+survived,
	)
	caller := fixture.startCaller(t, release)
	daemonfixture.WaitForMarker(t, ready, hanglimit.Duration)
	pid, err := strconv.Atoi(strings.TrimSpace(daemonfixture.ReadMarker(t, pidMarker)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid daemon PID: %d: %v", pid, err)
	}
	before, err := processid.ObserveNative(pid)
	if err != nil || !before.Present || before.StartToken == "" {
		t.Fatalf("daemon was not alive before interruption: %+v: %v", before, err)
	}
	fixture.daemon = processid.Identity{PID: pid, StartToken: before.StartToken}
	if err = errors.Join(stimulus.Trigger(caller.trigger), caller.closeTrigger()); err != nil {
		t.Fatalf("interrupt caller process group: %v", err)
	}
	select {
	case <-caller.done:
		fixture.joined = true
		requirePrivateDaemonCallerSIGTERM(t, caller.err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("caller did not die from its process-group interruption")
	}
	after, err := processid.ObserveNative(pid)
	if err != nil || !after.Present || after.StartToken != before.StartToken {
		t.Fatalf("same daemon was not alive after caller group interruption: before=%+v after=%+v err=%v", before, after, err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if closureErr := waitPrivateDaemonTestUnavailable(fixture.daemon, hanglimit.Duration); closureErr != nil {
		t.Fatalf("daemon did not close after release: %v", closureErr)
	}
	daemonfixture.WaitForMarker(t, survived, hanglimit.Duration)
}

func requirePrivateDaemonCallerSIGTERM(t *testing.T, err error) {
	t.Helper()
	var exited *exec.ExitError
	if !errors.As(err, &exited) {
		t.Fatalf("caller did not exit from SIGTERM: %v", err)
	}
	status, valid := exited.Sys().(syscall.WaitStatus)
	if !valid || !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Fatalf("caller exit was not SIGTERM: %v", err)
	}
}
