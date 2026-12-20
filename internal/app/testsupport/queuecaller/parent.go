package queuecaller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/stimulus"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	queueprocess "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/process"
)

const (
	queueMaintenanceLaunchHelper = "DELEGATE_TEST_QUEUE_MAINTENANCE_LAUNCH"
	queueMaintenanceParentReady  = "DELEGATE_TEST_QUEUE_MAINTENANCE_PARENT_READY"
)

func Launch(t *testing.T) {
	t.Helper()
	root := os.Getenv(queueMaintenanceLaunchHelper)
	if root == "" {
		t.Skip("subprocess helper")
	}
	executable, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = queueprocess.LaunchQueueMaintenanceOwnerWithEnvironment(context.Background(), executable, root, pueueenv.Default()); err != nil {
		t.Fatal(err)
	}
	if readyPath := os.Getenv(queueMaintenanceParentReady); readyPath != "" {
		if err = os.WriteFile(readyPath, []byte("ready\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// A successful interruption terminates this helper before Await returns.
		t.Fatal(stimulus.Await(os.Stdin))
	}
	// This fixture proves the independent owner survives the launching process.
	os.Exit(0)
}

type Caller struct {
	command   *exec.Cmd
	stdin     io.WriteCloser
	output    bytes.Buffer
	readyPath string
	started   bool
	waited    bool
}

func Start(t *testing.T, root string) *Caller {
	t.Helper()
	executable := Executable(t)
	caller := &Caller{readyPath: filepath.Join(root, ".supervisor", "maintenance-parent-ready")}
	t.Cleanup(func() { caller.cleanup(t) })
	caller.command = exec.Command(executable, "-test.run", "^TestQueueMaintenanceLaunchParent$", "-test.count=1")
	caller.command.Env = append(
		os.Environ(),
		queueMaintenanceLaunchHelper+"="+root,
		queueMaintenanceParentReady+"="+caller.readyPath,
	)
	stdin, err := caller.command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	caller.stdin = stdin
	caller.command.Stdout = &caller.output
	caller.command.Stderr = &caller.output
	if err = lifetimesession.ConfigureIndependentSession(caller.command); err != nil {
		t.Fatal(err)
	}
	if err = caller.command.Start(); err != nil {
		t.Fatal(err)
	}
	caller.started = true
	runtimefixture.WaitForTestPath(t, caller.readyPath)
	return caller
}

func (caller *Caller) Interrupt(t *testing.T) {
	t.Helper()
	triggerErr := stimulus.Trigger(caller.stdin)
	caller.closeStdin(t)
	waitErr := caller.wait()
	if triggerErr != nil {
		t.Fatalf("interrupt caller: %v, wait: %v: %s", triggerErr, waitErr, caller.output.Bytes())
	}
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) {
		t.Fatalf("caller wait=%v, want SIGTERM: %s", waitErr, caller.output.Bytes())
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Fatalf("caller exit=%v, want SIGTERM: %s", waitErr, caller.output.Bytes())
	}
}

func (caller *Caller) closeStdin(t *testing.T) {
	t.Helper()
	if caller.stdin == nil {
		return
	}
	if err := caller.stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Error(err)
	}
	caller.stdin = nil
}

func (caller *Caller) wait() error {
	if !caller.started || caller.waited {
		return nil
	}
	err := caller.command.Wait()
	caller.waited = true
	return err
}

func (caller *Caller) cleanup(t *testing.T) {
	t.Helper()
	caller.closeStdin(t)
	if caller.started && !caller.waited {
		if waitErr := caller.wait(); waitErr != nil {
			t.Logf("cleanup wait for caller helper: %v", waitErr)
		}
	}
}

func Executable(t *testing.T) string {
	t.Helper()
	executable, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	return executable
}

func Exit(t *testing.T, root string) {
	t.Helper()
	executable := Executable(t)
	parent := exec.Command(executable, "-test.run", "^TestQueueMaintenanceLaunchParent$", "-test.count=1")
	parent.Env = append(os.Environ(), queueMaintenanceLaunchHelper+"="+root)
	if output, runErr := parent.CombinedOutput(); runErr != nil {
		t.Fatalf("maintenance launch parent: %v: %s", runErr, output)
	}
}
