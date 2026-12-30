package residentfixture

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Maintenance(t *testing.T, root string, store *taskdir.Store, registry func() predicate.Registry, trackPending func(<-chan struct{})) {
	t.Helper()
	runner := applaunch.Executable(t)
	intent := resourceResidentIntent(t, store, runner)
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	lease, acquired, err := infrastructure.TryAcquireLease(ctx, filepath.Join(root, ".infrastructure-owner.lock"))
	if err != nil || !acquired {
		t.Fatalf("resident lease: acquired=%t error=%v", acquired, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		t.Fatal(errors.Join(err, lease.Close()))
	}
	command := exec.Command(runner, "-test.run=^TestSupervisorMaintenanceTransportResidentProcess$", hanglimit.ChildTimeout, "--", "--maintenance-transport-resident", "--infrastructure-owner", "--root", root, "--root-id", store.RootID, "--sequence", "1", "--epoch", reference.Epoch, "--intent-sha256", reference.IntentSHA256)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	done := make(chan error, 1)
	closed := make(chan struct{})
	// The component may dispose of this namespace only after the separate
	// resident's original Wait and positive native closure have both completed.
	trackPending(closed)
	started := false
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if !started {
			close(closed)
		} else {
			cleanup, finish := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
			joined := closeRemoteResourceResident(t, cleanup, reader, reference, done, &output)
			finish()
			if joined {
				close(closed)
			}
		}
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = publishResourceResidentIntent(ctx, store, intent); err != nil {
		t.Fatal(err)
	}
	if err = lifetimesession.ConfigureIndependentSession(command); err != nil {
		t.Fatal(err)
	}
	err = lease.WithHeldFile(ctx, func(file *os.File) error {
		command.ExtraFiles = []*os.File{file}
		return command.Start()
	})
	if err != nil {
		t.Fatal(err)
	}
	started = true
	go func() { done <- command.Wait() }()
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	awaitMaintenanceTransportResident(t, ctx, reader, reference)
}

func awaitMaintenanceTransportResident(t *testing.T, ctx context.Context, reader *taskdir.ReadOnlyStore, reference infrastartup.StartupReference) {
	t.Helper()
	for {
		observed, err := infraclient.ProbeOwner(ctx, reader)
		if err == nil && observed == reference {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("resident did not authenticate: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
