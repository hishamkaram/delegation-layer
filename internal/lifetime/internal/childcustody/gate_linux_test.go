package childcustody

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

// A real child holds the observed identity until the owner closes stdin. The
// delivery seam releases that pipe instead of granting tests signal authority.
type pidChild struct {
	g          *gate
	ref        processidentity.ProcessRef
	release    func() error
	deliveries atomic.Int32
	handed     chan struct{}
	done       chan struct{}
}

func launchPIDChild(t *testing.T, blocking func(int) error) *pidChild {
	t.Helper()
	cmd := exec.Command("cat")
	cmd.Dir = t.TempDir()
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	f := &pidChild{release: sync.OnceValue(input.Close), handed: make(chan struct{}), done: make(chan struct{})}
	if err = cmd.Start(); err != nil {
		t.Fatal(errors.Join(err, f.release()))
	}
	f.ref, err = processwatch.ObserveStartedProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(errors.Join(err, f.release(), cmd.Wait()))
	}
	f.g = &gate{
		process: cmd.Process, pid: cmd.Process.Pid,
		withHandle: func(func(uintptr)) error { return os.ErrNoHandle },
		probe: func(pid, flags int) error {
			if flags == 0 {
				return blocking(pid)
			}
			var info unix.Siginfo
			return unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT|flags, nil)
		},
		kill: func() error {
			f.deliveries.Add(1)
			return f.release()
		},
	}
	var waitErr error
	// Keep the child finite even if abort blocks on a lock held across waitid.
	expired := make(chan error, 1)
	watchdog := time.AfterFunc(10*time.Second, func() {
		expired <- f.release()
	})
	t.Cleanup(func() {
		if !watchdog.Stop() {
			t.Errorf("child needed the watchdog to close stdin: %v", <-expired)
		}
		if closeErr := f.release(); closeErr != nil {
			t.Error(closeErr)
		}
		<-f.done
		if waitErr != nil {
			t.Error(waitErr)
		}
	})
	go func() {
		defer close(f.done)
		waitErr = f.g.reap(func() error {
			close(f.handed)
			return cmd.Wait()
		})
	}()
	return f
}

func TestPIDAbortProgressWhileWaitidBlocks(t *testing.T) {
	blocked := make(chan struct{})
	var attempts int
	f := launchPIDChild(t, func(pid int) error {
		attempts++
		if attempts == 1 {
			return unix.EAGAIN
		}
		if attempts == 2 {
			close(blocked)
		}
		var info unix.Siginfo
		return unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
	})
	select {
	case <-blocked:
	case <-f.handed:
		t.Fatal("transient waitid error granted the reap")
	case <-time.After(5 * time.Second):
		t.Fatal("waitid was not retried")
	}
	if err := f.g.abort(t.Context(), f.ref); err != nil {
		t.Fatal(err)
	}
	if f.deliveries.Load() != 1 {
		t.Fatal("the blocked waiter prevented delivery")
	}
	<-f.done
	if err := f.g.abort(t.Context(), f.ref); err != nil || f.deliveries.Load() != 1 {
		t.Fatalf("abort after Wait was not inert: %v", err)
	}
}

func TestPIDAbortCannotRaceReapHandoff(t *testing.T) {
	for _, tc := range []struct {
		name        string
		probe, want error
	}{
		{"unsupported", unix.ENOSYS, scopeerr.ErrUnsupported},
		{"no child", unix.ECHILD, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := launchPIDChild(t, func(int) error { return tc.probe })
			select {
			case <-f.handed:
			case <-time.After(5 * time.Second):
				t.Fatal("the sole Wait did not receive custody")
			}
			// The live token and nonblocking probe both still match. Only the
			// handoff prevents delivery to a PID now eligible for reaping.
			err := f.g.abort(t.Context(), f.ref)
			if !errors.Is(err, tc.want) || f.deliveries.Load() != 0 {
				t.Fatalf("abort after handoff: %v, deliveries = %d", err, f.deliveries.Load())
			}
		})
	}
}
