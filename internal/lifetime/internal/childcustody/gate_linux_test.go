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
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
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

func probeChild(pid, flags int) error {
	var info unix.Siginfo
	return unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT|flags, nil)
}

func launchPIDChild(t *testing.T, probe func(int, int) error) *pidChild {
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
		probe:      probe,
		kill: func() error {
			f.deliveries.Add(1)
			return f.release()
		},
	}
	var waitErr error
	// Keep the child finite even if abort blocks on a lock held across waitid.
	expired := make(chan error, 1)
	watchdog := time.AfterFunc(hanglimit.Duration, func() {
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
	f := launchPIDChild(t, func(pid, flags int) error {
		if flags != 0 {
			return probeChild(pid, flags)
		}
		attempts++
		if attempts == 1 {
			return unix.EAGAIN
		}
		if attempts == 2 {
			close(blocked)
		}
		return probeChild(pid, flags)
	})
	select {
	case <-blocked:
	case <-f.handed:
		t.Fatal("transient waitid error granted the reap")
	case <-time.After(hanglimit.Duration):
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
		{"permission", unix.EPERM, scopeerr.ErrUnsupported},
		{"access", unix.EACCES, scopeerr.ErrUnsupported},
		{"invalid", unix.EINVAL, scopeerr.ErrUnsupported},
		{"no child", unix.ECHILD, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := launchPIDChild(t, func(pid, flags int) error {
				if flags == 0 {
					return tc.probe
				}
				return probeChild(pid, flags)
			})
			select {
			case <-f.handed:
			case <-time.After(hanglimit.Duration):
				t.Fatal("the sole Wait did not receive custody")
			}
			// The live token and nonblocking probe both still match. Only the
			// handoff prevents delivery to a PID now eligible for reaping.
			err := f.g.abort(t.Context(), f.ref)
			if !errors.Is(err, tc.want) || (tc.want != nil && !errors.Is(err, tc.probe)) || f.deliveries.Load() != 0 {
				t.Fatalf("abort after handoff: %v, deliveries = %d", err, f.deliveries.Load())
			}
		})
	}
}

func TestPIDAbortProbeRefusalAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cause       error
		unsupported bool
		recheck     bool
	}{
		{"unavailable", unix.ENOSYS, true, false},
		{"permission", unix.EPERM, true, false},
		{"access", unix.EACCES, true, false},
		{"invalid", unix.EINVAL, true, false},
		{"locked recheck", unix.EPERM, true, true},
		{"transient", unix.EAGAIN, false, false},
		{"io", unix.EIO, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var probes int
			f := launchPIDChild(t, func(pid, flags int) error {
				if flags == unix.WNOHANG {
					probes++
					switch {
					case probes == 1:
						return unix.EINTR
					case probes == 2 && !tc.recheck, probes == 3 && tc.recheck:
						return tc.cause
					}
				}
				return probeChild(pid, flags)
			})
			err := f.g.abort(t.Context(), f.ref)
			if !errors.Is(err, tc.cause) || errors.Is(err, scopeerr.ErrUnsupported) != tc.unsupported || f.deliveries.Load() != 0 {
				t.Fatalf("abort after waitid %v: %v, want unsupported=%t and zero deliveries, got %d", tc.cause, err, tc.unsupported, f.deliveries.Load())
			}
			if err = f.g.abort(t.Context(), f.ref); err != nil || f.deliveries.Load() != 1 {
				t.Fatalf("retry after successful probe: %v, deliveries = %d", err, f.deliveries.Load())
			}
		})
	}
}
