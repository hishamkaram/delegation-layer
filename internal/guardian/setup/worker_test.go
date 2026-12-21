//go:build darwin || linux

package setup

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestDefaultAbortBindsInjectedWaitExactlyOnce(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Dir = t.TempDir()
	waits := 0
	options := withWorkerProcessDefaults(Options{Worker: cmd, WaitWorker: func(got *exec.Cmd) error {
		waits++
		if got != cmd {
			return errors.New("unrelated command reached injected wait")
		}
		return got.Wait()
	}})
	if err := options.StartWorker(cmd); err != nil {
		t.Fatal(err)
	}
	// Only the owning command may consume its Wait, including after a
	// rejected mismatch. The ordinary child terminates independently.
	wrongErr := options.WaitWorker(&exec.Cmd{})
	waitErr := options.WaitWorker(cmd)
	repeatErr := options.WaitWorker(cmd)
	if wrongErr == nil || waitErr != nil || repeatErr == nil || waits != 1 {
		t.Fatalf("injected Wait called %d times: mismatch=%v owner=%v repeat=%v", waits, wrongErr, waitErr, repeatErr)
	}
}

func TestDefaultAbortOnlyBindsSuccessfulStart(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Dir = t.TempDir()
	failure := errors.New("start failed before launch")
	starts := 0
	options := withWorkerProcessDefaults(Options{Worker: cmd, StartWorker: func(got *exec.Cmd) error {
		starts++
		if starts == 1 {
			return failure
		}
		return got.Start()
	}})
	if err := options.StartWorker(cmd); !errors.Is(err, failure) {
		t.Fatalf("failed start = %v", err)
	}
	if options.WaitWorker(cmd) == nil || options.KillUnwaitedWorker(cmd) == nil {
		t.Fatal("failed Start granted custody")
	}
	if err := options.StartWorker(cmd); err != nil {
		t.Fatal(err)
	}
	repeatErr := options.StartWorker(cmd)
	waitErr := options.WaitWorker(cmd)
	if starts != 2 || repeatErr == nil || waitErr != nil {
		t.Fatalf("starts=%d, repeat=%v, wait=%v", starts, repeatErr, waitErr)
	}
}

func TestDefaultAbortRejectsUnwaitedKillOnceWaitBegins(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Dir = t.TempDir()
	var options Options
	var lateErr error
	options = withWorkerProcessDefaults(Options{Worker: cmd, WaitWorker: func(got *exec.Cmd) error {
		lateErr = options.KillUnwaitedWorker(got)
		return got.Wait()
	}})
	if err := options.StartWorker(cmd); err != nil {
		t.Fatal(err)
	}
	if err := options.WaitWorker(cmd); err != nil || !errors.Is(lateErr, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("kill inside Wait = %v, Wait = %v", lateErr, err)
	}
}
