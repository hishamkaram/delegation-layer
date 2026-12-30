package remoteuse_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

func TestRemoteByteLeaseSerializesUploadAndRetirement(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	id := strings.Repeat("c", 32)
	shared, err := s.AcquireRemoteByteUse(t.Context(), id, true, false)
	testassert.Must(t, err)
	if _, err = s.AcquireRemoteByteUse(t.Context(), id, true, true); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("active upload did not block %v", err)
	}
	testassert.Must(t, shared.Close())
	exclusive, err := s.AcquireRemoteByteUse(t.Context(), id, true, true)
	testassert.Must(t, err)
	testassert.Must(t, exclusive.Close())
	if _, err = os.Stat(filepath.Join(s.Root, "remote-refs", id, ".byte-use.lock")); err != nil {
		t.Fatal("lease identity was unlinked", err)
	}
}

func TestRemoteByteLeaseProcessExitReleasesOwnership(t *testing.T) {
	if os.Getenv("DELEGATE_REMOTE_BYTE_CHILD") == "1" {
		// A failed parent close must not strand this deliberately unclean child.
		time.AfterFunc(2*hanglimit.Duration, func() { os.Exit(6) })
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		owner, err := taskdir.OpenStoreWithPredicatesContext(ctx, os.Getenv("DELEGATE_REMOTE_BYTE_ROOT"), predicate.Default())
		if err != nil {
			os.Exit(2)
		}
		held, err := owner.AcquireRemoteByteUse(ctx, strings.Repeat("a", 32), true, false)
		if err != nil {
			os.Exit(3)
		}
		if _, err = fmt.Fprint(os.Stdout, "locked"); err != nil {
			os.Exit(4)
		}
		if _, err = io.Copy(io.Discard, os.Stdin); err != nil {
			os.Exit(5)
		}
		runtime.KeepAlive(held)
		os.Exit(0) // Deliberately bypass cleanup to prove kernel release for this owned fixture.
	}
	owner := storefixture.Open(t, taskdir.InitStore)
	testassert.Must(t, observeLease(t, owner))
	lease, err := owner.AcquireRemoteByteUse(t.Context(), strings.Repeat("a", 32), true, true)
	testassert.Must(t, err)
	testassert.Must(t, lease.Close())
}

// The child can only release its lease by exiting. Keep one owner for the
// input close and the matching Wait even on an early observation failure.
func observeLease(t *testing.T, owner *taskdir.Store) (resultErr error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate remote byte lease fixture: %w", err)
	}
	command := exec.Command(self, "-test.run=^TestRemoteByteLeaseProcessExitReleasesOwnership$")
	command.Dir = owner.Root
	command.Env = append(raceenv.Prepare(os.Environ()), "DELEGATE_REMOTE_BYTE_CHILD=1", "DELEGATE_REMOTE_BYTE_ROOT="+owner.Root)
	childIn, input, err := os.Pipe()
	if err != nil {
		return err
	}
	started := false
	defer func() {
		resultErr = errors.Join(resultErr, input.Close())
		if started {
			resultErr = errors.Join(resultErr, command.Wait())
		}
	}()
	output, childOut, err := os.Pipe()
	if err != nil {
		return errors.Join(err, childIn.Close())
	}
	defer func() { resultErr = errors.Join(resultErr, output.Close()) }()
	command.Stdin, command.Stdout = childIn, childOut
	err = command.Start()
	started = err == nil
	if err = errors.Join(err, childIn.Close(), childOut.Close()); err != nil {
		return err
	}
	if err = output.SetReadDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		return err
	}
	ready := make([]byte, 6)
	if _, err = io.ReadFull(output, ready); err != nil {
		return err
	}
	if string(ready) != "locked" {
		return errors.New("missing ownership acknowledgement")
	}
	lease, err := owner.AcquireRemoteByteUse(t.Context(), strings.Repeat("a", 32), true, true)
	if lease != nil {
		return errors.Join(errors.New("child lease did not exclude retirement"), err, lease.Close())
	}
	if err == nil {
		return errors.New("no lease or contention reported while child held lease")
	}
	if !errors.Is(err, task.ErrLockBusy) {
		return fmt.Errorf("child lease not held: %w", err)
	}
	return nil
}
