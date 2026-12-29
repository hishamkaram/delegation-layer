//go:build linux

package lifetime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/orphan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/pidfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLinuxPIDCollisionPreservesAdoptedIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zombie.pid")
	if err := os.WriteFile(path+".tmp", []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := newAdoptionFixture(t)
	cmd := orphan.LinuxZombie(t, path)
	var output bytes.Buffer
	cmd.Stdout = &output
	waitErr, proofErr := fixture.run(cmd)
	var failure *exec.ExitError
	if !errors.As(waitErr, &failure) || !bytes.Contains(output.Bytes(), []byte("zombie.pid.tmp")) {
		t.Fatalf("expected PID publication failure: wait=%v adoption=%v stdout=%s", waitErr, proofErr, output.String())
	}
	if data, readErr := os.ReadFile(path + ".tmp"); readErr != nil || string(data) != "occupied" {
		t.Errorf("publication changed unrelated stage: data=%q err=%v", data, readErr)
	}
	if proofErr != nil || fixture.childRef.PID() <= 1 {
		t.Fatalf("missing independent adopted child identity: pid=%d err=%v", fixture.childRef.PID(), proofErr)
	}
	fixture.assertReaped(t)
}

type linuxOrphanFixture struct {
	scope             *Scope
	rootRef, childRef launchidentity.LaunchRef
	started           bool
}

func newAdoptionFixture(t *testing.T) *linuxOrphanFixture {
	t.Helper()
	scope, err := Open(testProcessGroupRef(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { settleAdoption(t, scope) })
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatal(err)
	}
	return &linuxOrphanFixture{scope: scope}
}

func (f *linuxOrphanFixture) requirePublication(t *testing.T, cmd *exec.Cmd, path string) {
	t.Helper()
	waitErr, proofErr := f.run(cmd)
	if err := errors.Join(waitErr, proofErr); err != nil {
		t.Fatalf("orphan root helper: %v", err)
	}
	if published := pidfixture.Wait(t, path); published != f.childRef.PID() {
		t.Fatalf("published PID %d, adopted %d", published, f.childRef.PID())
	}
}

func (f *linuxOrphanFixture) assertReaped(t *testing.T) {
	t.Helper()
	childPID := f.childRef.PID()
	waitForLinuxWaitableZombie(t, childPID)
	if empty, observeErr := f.scope.Empty([]launchidentity.LaunchRef{f.rootRef}); observeErr != nil || !empty {
		t.Fatalf("adopted scope: empty=%v err=%v", empty, observeErr)
	}
	if present, _, _, inspectErr := procfs.Inspect(childPID); inspectErr != nil || present {
		t.Fatalf("adopted PID %d remains after cleanup: present=%v err=%v", childPID, present, inspectErr)
	}
}

func settleAdoption(t *testing.T, scope *Scope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if err := scopepoll.UntilEmpty(ctx, scopepoll.Interval, func() (bool, error) {
		return scope.EmptyContext(ctx, nil)
	}, scopepoll.Sleep); err != nil {
		t.Errorf("cleanup adoption scope: %v", err)
	}
	cleanupProcessGroupTestScope(t, scope)
}

func (f *linuxOrphanFixture) run(cmd *exec.Cmd) (error, error) {
	if err := f.scope.Configure(cmd); err != nil {
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{writer}
	if err = cmd.Start(); err != nil {
		return nil, errors.Join(err, reader.Close(), writer.Close())
	}
	f.started = true
	closeErr := writer.Close()
	f.rootRef, err = f.scope.ObserveStarted(cmd.Process.Pid)
	// Wait even if observation or publication fails. Only after this Wait
	// may the subreaper's scope consume an adopted zombie.
	waitErr := cmd.Wait()
	var adoptionErr error
	f.childRef, adoptionErr = readAdoptedIdentity(reader)
	return waitErr, errors.Join(closeErr, err, adoptionErr, reader.Close())
}

func readAdoptedIdentity(reader *os.File) (launchidentity.LaunchRef, error) {
	if err := reader.SetReadDeadline(time.Now().Add(hanglimit.Duration)); err != nil {
		return launchidentity.LaunchRef{}, err
	}
	var pid int
	if _, err := fmt.Fscanln(reader, &pid); err != nil {
		return launchidentity.LaunchRef{}, err
	}
	if pid <= 1 {
		return launchidentity.LaunchRef{}, fmt.Errorf("invalid adopted PID %d", pid)
	}
	// This private channel comes from the intermediary, never the public PID
	// file. An adopted child cannot be recycled before its first consuming Wait.
	record, _, err := procfs.LiveRecord(pid)
	if err != nil {
		return launchidentity.LaunchRef{}, err
	}
	if record.PID != pid || record.ParentPID != os.Getpid() || record.PGID != pid || record.SessionID != pid {
		return launchidentity.LaunchRef{}, fmt.Errorf("PID %d is not our adopted session leader", pid)
	}
	return launchidentity.NewLaunchRef(pid, record.StartToken, record.PGID)
}
