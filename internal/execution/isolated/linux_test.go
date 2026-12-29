//go:build linux

package isolated

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const nativeWaitRole = "DELEGATE_NATIVE_WAIT_TEST_ROLE"

func TestNativeCommandTerminationPreservesDirectWait(t *testing.T) {
	switch role := os.Getenv(nativeWaitRole); role {
	case "":
		// Binding the cooperative owner makes its process a Linux subreaper.
		// Keep the test runner and its other children out of that scope.
		for _, phase := range []string{"observed", "pending"} {
			t.Run(phase, func(t *testing.T) {
				command := nativeWaitHelper(t, phase)
				command.Dir = t.TempDir()
				if output, err := command.CombinedOutput(); err != nil {
					t.Fatalf("isolated owner: %v\n%s", err, output)
				}
			})
		}
	case "observed", "pending":
		checkNativeCommandWait(t, role == "pending")
	case "callback":
		child := nativeWaitHelper(t, "descendant")
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		// Only a cooperative fallback can reach Wait here. On termination the
		// subreaper must collect this child, but leave the callback's Wait alone.
		_, readErr := io.Copy(io.Discard, os.Stdin)
		if err := errors.Join(readErr, child.Wait()); err != nil {
			t.Fatal(err)
		}
	case "descendant":
		if _, err := fmt.Fprintln(os.Stdout, os.Getpid()); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown native wait helper %q", role)
	}
}

func nativeWaitHelper(t *testing.T, role string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestNativeCommandTerminationPreservesDirectWait$", hanglimit.ChildTimeout)
	command.Env = append(os.Environ(), nativeWaitRole+"="+role)
	command.Dir = "."
	return command
}

func checkNativeCommandWait(t *testing.T, pending bool) {
	t.Helper()
	id, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	command := nativeWaitHelper(t, "callback")
	ready, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer closeNativeWaitFiles(t, ready, output)
	if err = ready.SetReadDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		t.Fatal(err)
	}
	owner, err := newNativeCommandLifetime(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	input, release, err := os.Pipe()
	if err != nil {
		t.Fatal(errors.Join(err, owner.close(t.Context())))
	}
	command.Stdin, command.Stdout, command.Stderr = input, output, os.Stderr
	var descendant int
	var stopping chan error
	startErr := owner.StartCommand(command, func() error {
		if err := command.Start(); err != nil {
			return err
		}
		if _, err := fmt.Fscanln(ready, &descendant); err != nil {
			return err
		}
		if pending {
			stopping = make(chan error, 1)
			go func() { stopping <- owner.Terminate(t.Context()) }()
			return awaitNativeStop(owner)
		}
		return nil
	})
	var stopErr error
	if stopping != nil {
		stopErr = <-stopping
	} else {
		stopErr = owner.Terminate(t.Context())
	}
	// Hold the callback's single Wait until the real scope finishes its
	// termination census. EOF also releases both helpers if termination failed.
	if stopErr != nil {
		closeNativeWaitFiles(t, input, release)
	} else {
		defer closeNativeWaitFiles(t, input, release)
	}
	var waitErr error
	if command.Process != nil {
		waitErr = receipt.CallbackWaitError(command.Wait())
	}
	closeErr := owner.close(t.Context())
	if startErr != nil || stopErr != nil || closeErr != nil {
		t.Errorf("start=%v stop=%v close=%v", startErr, stopErr, closeErr)
	}
	assertNativeWaitOutcome(t, command, descendant, waitErr)
}

func assertNativeWaitOutcome(t *testing.T, command *exec.Cmd, descendant int, waitErr error) {
	t.Helper()
	if command.Process == nil || descendant <= 1 || descendant == command.Process.Pid {
		t.Fatalf("expected distinct callback and descendant, got %v and %d", command.Process, descendant)
	}
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", descendant)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("adopted descendant %d still present or unverifiable: %v", descendant, err)
	}
	state := command.ProcessState
	if state == nil || state.Pid() != command.Process.Pid {
		t.Fatalf("callback Wait lost process %d: state=%v err=%v", command.Process.Pid, state, waitErr)
	}
	status, ok := state.Sys().(syscall.WaitStatus)
	var exit *exec.ExitError
	if !ok || !status.Signaled() || !errors.As(waitErr, &exit) || exit.ProcessState != state ||
		!receipt.ExpectedTimeout(errors.Join(context.DeadlineExceeded, waitErr)) {
		t.Fatalf("expected signaled callback Wait for deadline: state=%v err=%v", state, waitErr)
	}
}

func awaitNativeStop(owner *nativeCommandLifetime) error {
	watchdog := time.Now().Add(hanglimit.Duration)
	for time.Now().Before(watchdog) {
		owner.mu.Lock()
		stopped := owner.stopped
		owner.mu.Unlock()
		if stopped {
			return nil
		}
		runtime.Gosched()
	}
	return errors.New("termination did not start during pending launch")
}

func closeNativeWaitFiles(t *testing.T, reader, writer *os.File) {
	t.Helper()
	if err := errors.Join(reader.Close(), writer.Close()); err != nil {
		t.Error(err)
	}
}
