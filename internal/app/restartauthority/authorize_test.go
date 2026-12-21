package restartauthority_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/restartauthority"
	restartfixture "github.com/hishamkaram/delegation-layer/internal/app/restartauthority/testsupport"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func runtimeAuthorizationFixture(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, restartstate.RuntimeRestartReference, supervisorref.SupervisorRef) {
	t.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	binding := meta.SupervisorConfig
	binding.ConfigPath = supervisorroot.ConfigPath(store.Root)
	from := seedRuntimeAuthorizationIntent(t, store, 1)
	return store, td, from, binding
}

func seedRuntimeAuthorizationIntent(t *testing.T, store *taskdir.Store, sequence uint64) restartstate.RuntimeRestartReference {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Immutable subject data only; no native owner or daemon authority is claimed.
	inputs := infrastartup.StartupInputs{
		Kind: infrastartup.StartupRootOwner, Root: pin.Root(), RootID: pin.RootID(),
		RootDevice: pin.Device(), RootInode: pin.Inode(),
		BootID:    "linux:11111111-2222-3333-4444-555555555555",
		Artifacts: infrastartup.Artifacts{Runner: filepath.Join(store.Root, "fixture-runner")},
		Context:   infralaunch.LaunchContextReference{SHA256: strings.Repeat("a", 64)},
	}
	digest, err := inputs.Digest()
	if err != nil {
		t.Fatal(err)
	}
	intent := infrastartup.StartupIntent{
		Protocol: infraprotocol.RecordProtocolVersion, Sequence: sequence, Epoch: fmt.Sprintf("%032x", sequence),
		Inputs: inputs, InputsSHA256: digest,
		AcceptedAt: "2026-11-03T00:00:00Z", Deadline: "2026-11-03T00:00:30Z",
	}
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := control.PutContext(t.Context(), fmt.Sprintf("intent-%020d.json", intent.Sequence), intent)
	if err = errors.Join(writeErr, control.Close()); err != nil {
		t.Fatal(err)
	}
	startup, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	token, err := infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: store.RootID, Startup: startup})
	if err != nil {
		t.Fatal(err)
	}
	return restartstate.RuntimeRestartReference(token)
}

func TestRuntimeRestartAuthorizationRequiresExactFenceForPreparation(t *testing.T) {
	store, td, from, binding := runtimeAuthorizationFixture(t)
	err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		if err := restartauthority.Authorize(ctx, store, from, binding, nil); !errors.Is(err, supervisormaintenance.ErrRuntimeQuiescenceBusy) {
			t.Fatalf("unfenced prepared task bypassed strict closure: %v", err)
		}
		restartfixture.WriteFence(t, ctx, store.Root, binding, from)
		return restartauthority.Authorize(ctx, store, from, binding, nil)
	})
	if err != nil {
		t.Fatalf("exact fenced preparation could not be observed: %v", err)
	}
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof != nil {
		t.Fatalf("fenced preparation fabricated closure: %+v %v", observed, err)
	}
}

func TestRuntimeRestartAuthorizationRefusesUnownedBootstrap(t *testing.T) {
	store, _, from, binding := runtimeAuthorizationFixture(t)
	restartfixture.WriteFence(t, t.Context(), store.Root, binding, from)
	if err := restartauthority.Authorize(t.Context(), store, from, binding, nil); err == nil {
		t.Fatal("matching journal replaced actual bootstrap authority")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := restartauthority.Authorize(ctx, store, from, binding, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled restart policy returned %v", err)
	}
}

func TestRuntimeRestartAuthorizationRefusesMismatchedOrBusyFence(t *testing.T) {
	for _, subject := range []string{"reference", "binding", "queue"} {
		t.Run(subject, func(t *testing.T) {
			store, _, from, binding := runtimeAuthorizationFixture(t)
			restartfixture.WriteFence(t, t.Context(), store.Root, binding, from)
			var jobs []queuestatus.Job
			switch subject {
			case "reference":
				from = seedRuntimeAuthorizationIntent(t, store, 2)
			case "binding":
				binding.Endpoint = "unix:" + filepath.Join(store.Root, "other.sock")
			case "queue":
				jobs = []queuestatus.Job{{ID: 1, State: queueprotocol.StateRunning}}
			}
			err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
				return restartauthority.Authorize(ctx, store, from, binding, jobs)
			})
			if err == nil {
				t.Fatal("mismatched subject or active queue was authorized")
			}
			if subject == "queue" && !errors.Is(err, supervisormaintenance.ErrRuntimeQuiescenceBusy) {
				t.Fatalf("active queue refusal lost busy classification: %v", err)
			}
			if _, err = store.PinRootContext(t.Context()); err != nil {
				t.Fatalf("policy closed its borrowed store: %v", err)
			}
		})
	}
}
