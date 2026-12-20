package acceptedtarget

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/preparationprobe"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Start(t *testing.T, owner *preparationprobe.Owner, predecessor supervisorref.SupervisorRef) (supervisorref.SupervisorRef, processidentity.ProcessRef, <-chan struct{}) {
	t.Helper()
	target := predecessor
	target.DaemonExecutable = filepath.Join(owner.Base(), "bundle", "accepted-pueued")
	supervisorfixtureexecutable.WriteExecutable(t, target.DaemonExecutable, "#!/bin/sh\nexec /bin/cat > /dev/null\n")
	input, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(target.DaemonExecutable, "-c", target.ConfigPath)
	command.Stdin, command.Stdout, command.Stderr = input, io.Discard, io.Discard
	done := make(chan struct{})
	var started bool
	var waitErr error
	// Registered before Start: EOF cooperatively ends this exact child; its
	// sole Wait joins before preparationprobe.Owner closes/removes any borrowed root.
	t.Cleanup(func() {
		if closeErr := release.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if closeErr := input.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			t.Error(closeErr)
		}
		if started {
			<-done
			if waitErr != nil {
				t.Error(waitErr)
			}
		}
	})
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	started = true
	go func() {
		waitErr = command.Wait()
		close(done)
	}()
	if err = input.Close(); err != nil {
		t.Fatal(err)
	}
	if err = owner.RegisterDaemonWait(owner.Root(), command.Process.Pid, done); err != nil {
		t.Fatal(err)
	}
	birth, err := processwatch.ObserveProcess(command.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return target, birth, done
}
