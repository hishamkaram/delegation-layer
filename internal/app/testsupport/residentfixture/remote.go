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
	"github.com/hishamkaram/delegation-layer/internal/lifetime/residency"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Remote holds the namespace until the child Wait and owner closure both finish.
type Remote struct{ retain bool }

func (r *Remote) Retained() bool { return r.retain }

type Read func(context.Context, string, *taskdir.RootPin) (*taskdir.ReadOnlyStore, error)

func (r *Remote) Start(t *testing.T, store *taskdir.Store, registry func() predicate.Registry, read Read) {
	t.Helper()
	runner := applaunch.Executable(t)
	intent := resourceResidentIntent(t, store, runner)
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	lease, acquired, err := infrastructure.TryAcquireLease(ctx, filepath.Join(store.Root, ".infrastructure-owner.lock"))
	if err != nil || !acquired {
		t.Fatalf("resident election: %t %v", acquired, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, registry())
	if err != nil {
		t.Fatal(errors.Join(err, lease.Close()))
	}
	command := exec.Command(runner, "-test.run=^TestRemoteResourceResidentProcess$", hanglimit.ChildTimeout, "--", "--remote-resource-resident", "--infrastructure-owner", "--root", store.Root, "--root-id", store.RootID, "--sequence", "1", "--epoch", reference.Epoch, "--intent-sha256", reference.IntentSHA256)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	done := make(chan error, 1)
	started := false
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		cleanup, finish := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer finish()
		if started {
			if closeRemoteResourceResident(t, cleanup, reader, reference, done, &output) {
				r.retain = false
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
	r.retain = true
	err = lease.WithHeldFile(ctx, func(file *os.File) error { command.ExtraFiles = []*os.File{file}; return command.Start() })
	if err != nil {
		r.retain = false
		t.Fatal(err)
	}
	started = true
	go func() { done <- command.Wait() }()
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	awaitResourceResident(t, ctx, store, read)
}

func awaitResourceResident(t *testing.T, ctx context.Context, store *taskdir.Store, read Read) {
	t.Helper()
	for {
		reader, err := read(ctx, store.Root, nil)
		if err == nil {
			process, processErr := infraclient.ObserveOwnerProcess(ctx, reader)
			if processErr == nil {
				reference, referenceErr := process.Reference()
				processErr = referenceErr
				if processErr == nil {
					processErr = residency.RequirePersistentProcess(reference)
				}
			}
			err = errors.Join(processErr, reader.Close())
		}
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("resident did not become authenticated: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
