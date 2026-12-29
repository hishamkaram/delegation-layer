//go:build darwin || linux

package pidvacancy

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestWorkerExitBeforeAndAfterReap(t *testing.T) {
	child := exec.Command("cat")
	child.Dir = t.TempDir()
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceValue(input.Close)
	if err = child.Start(); err != nil {
		t.Fatal(errors.Join(err, release()))
	}
	wait := sync.OnceValue(child.Wait)
	t.Cleanup(func() {
		if cleanupErr := errors.Join(release(), wait()); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
	pid := child.Process.Pid
	if gone, lookupErr := probe(pid); gone || lookupErr != nil {
		t.Fatalf("live PID: gone=%t err=%v", gone, lookupErr)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = Wait(ctx, pid); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled live observation: %v", err)
	}
	if err = release(); err != nil {
		t.Fatal(err)
	}
	guard, stop := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer stop()
	if err = Wait(guard, pid); err != nil {
		t.Fatalf("observe unreaped exit: %v", err)
	}
	if err = wait(); err != nil || child.ProcessState == nil || !child.ProcessState.Success() {
		t.Fatalf("exit observation consumed child status: %v", err)
	}
	if err = Wait(guard, pid); err != nil {
		t.Fatalf("observe vacant PID: %v", err)
	}
}

func TestUnknownOccupancyNeverProvesExit(t *testing.T) {
	for _, pid := range []int{-1, 0, 1} {
		if err := Wait(t.Context(), pid); !errors.Is(err, scopeerr.ErrInvalidLaunchRef) {
			t.Fatalf("invalid PID %d: %v", pid, err)
		}
	}
	for _, cause := range []error{unix.EPERM, unix.EACCES, unix.ECHILD, unix.ENOSYS, unix.EINVAL, unix.ENOENT} {
		if gone, err := vacant(-1, cause); gone || !errors.Is(err, cause) {
			t.Fatalf("lookup %v: gone=%t err=%v", cause, gone, err)
		}
	}
	if gone, err := vacant(0, nil); gone || !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("invalid group: gone=%t err=%v", gone, err)
	}
}
