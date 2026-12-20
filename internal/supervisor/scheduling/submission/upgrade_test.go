package submission_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type upgradeRealGateFixture struct {
	owner  controlfixture.ParentMigrationFixture
	client *pueue.Client
	adds   *atomic.Int32
	pin    taskdir.RootPin
}

func newUpgradeRealGateFixture(t *testing.T, kind string) upgradeRealGateFixture {
	t.Helper()
	f, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	// This installed test role acknowledges add but never executes a worker.
	source := strings.Replace(controlfixture.ParentMigrationClient, "  *) exit 64 ;;", "  add) printf '%s\\n' 7 ;;\n  *) exit 64 ;;", 1)
	if err := os.WriteFile(f.Target.ClientExecutable, []byte(source), 0o700); err != nil {
		t.Fatal(err)
	}
	adds := &atomic.Int32{}
	f.Options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "add") && !slices.Contains(event.Argv, "--help") {
			adds.Add(1)
		}
	}
	var client *pueue.Client
	var err error
	switch kind {
	case "alias":
		controlfixture.WriteContinuationAlias(t, f, f.Target)
		client, _, err = pueue.RecoverSavedWithPair(t.Context(), f.Store.Root, f.Target, f.Target.ClientExecutable, f.Target.DaemonExecutable, f.Options)
	case "temporary":
		changeUpgradeRealGateFixtureEndpoint(t, f.Target.ConfigPath)
		client, err = pueue.BindSavedForMigrationWithClient(t.Context(), f.Target, f.Target.ClientExecutable, f.Options)
	default:
		t.Fatalf("unknown retained transport %q", kind)
	}
	if err != nil || client == nil {
		t.Fatalf("retained transport setup: client=%t err=%v", client != nil, err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if client.Binding() != f.Target || client.RuntimeBinding().ConfigPath == f.Target.ConfigPath || supervisorroot.IsPrivateConfig(f.Store.Root, client.RuntimeBinding().ConfigPath) {
		t.Fatal("fixture did not retain private logical owner with non-primary runtime config")
	}
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return upgradeRealGateFixture{owner: f, client: client, adds: adds, pin: pin}
}

func changeUpgradeRealGateFixtureEndpoint(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config controlfixture.SavedRoutingFixtureConfig
	if err = json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	config.Shared.UnixSocketPath = filepath.Join(filepath.Dir(path), "next.sock")
	controlfixture.WriteContinuationFixtureRecord(t, path, config)
}

// A frozen valid journal is a durable input fixture. These tests exercise the
// public submission boundary, not the upgrade owner's admission policy.
func commitRealGateUpgradeFence(t *testing.T, f upgradeRealGateFixture) {
	t.Helper()
	type rootSubject struct {
		Path   string `json:"path"`
		ID     string `json:"id"`
		Device uint64 `json:"device"`
		Inode  uint64 `json:"inode"`
	}
	type drainSubject struct {
		Root        rootSubject                 `json:"root"`
		Predecessor supervisorref.SupervisorRef `json:"predecessor"`
		OperationID string                      `json:"operation_id"`
		Mode        string                      `json:"mode"`
		Phase       string                      `json:"phase"`
	}
	record := struct {
		SchemaVersion int          `json:"schema_version"`
		Drain         drainSubject `json:"drain_v1"`
	}{task.SchemaVersion, drainSubject{rootSubject{f.pin.Root(), f.pin.RootID(), f.pin.Device(), f.pin.Inode()}, f.client.Binding(), "upgrade-v1:" + strings.Repeat("d", 32), "operation_required", "draining"}}
	err := pueue.WithExistingBootstrapLockContext(t.Context(), f.pin.Root(), func(context.Context) error {
		controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(filepath.Dir(f.owner.Target.ConfigPath), "bootstrap.pending"), record)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func prepareRealGateUpgradeSubmission(t *testing.T, f upgradeRealGateFixture) (*taskdir.SubmissionReservation, *taskdir.TaskDir, queueprotocol.Launch) {
	t.Helper()
	subject := supervisorroutefixture.RoutedMetadataSourceForTask(t, f.owner, f.client.Binding(), strings.Repeat("e", 32))
	td, err := f.owner.Store.OpenTask(subject.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.ReserveSubmissionContext(t.Context(), f.client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	return permit, td, queueprotocol.Launch{RunnerExecutable: f.owner.Target.ClientExecutable, RootPath: f.owner.Store.Root, Supervised: true}
}

func TestUpgradeSubmissionGateFencesRetainedAliasAndTemporaryTransport(t *testing.T) {
	for _, kind := range []string{"alias", "temporary"} {
		t.Run(kind, func(t *testing.T) {
			f := newUpgradeRealGateFixture(t, kind)
			permit, _, launch := prepareRealGateUpgradeSubmission(t, f)
			commitRealGateUpgradeFence(t, f)
			_, err := f.client.SubmitStagedWithGate(t.Context(), permit, launch, submission.SubmissionGate(f.owner.Store.Root), func(queueobservation.Observation) error {
				t.Error("a refused submission reached its staged commit")
				return nil
			})
			if !errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
				t.Fatalf("real gate crossed retained %s Drain: adds=%d consumed=%t err=%v", kind, f.adds.Load(), permit.IsConsumed(), err)
			}
			if f.adds.Load() != 0 || permit.IsConsumed() {
				t.Fatalf("Drain reached real-gated add: adds=%d consumed=%t", f.adds.Load(), permit.IsConsumed())
			}
		})
	}
}

func TestRetainedPrivateTransportCannotBypassRealSubmissionGate(t *testing.T) {
	for _, kind := range []string{"alias", "temporary"} {
		t.Run(kind, func(t *testing.T) {
			f := newUpgradeRealGateFixture(t, kind)
			if kind == "alias" {
				complete, err := generationhistory.Complete(f.owner.Store.Root, f.client.Binding())
				if err != nil || complete {
					t.Fatalf("retained alias did not keep its generation incomplete: complete=%t err=%v", complete, err)
				}
				if _, err = submission.SubmissionGate(f.owner.Store.Root)(t.Context(), f.client.Binding()); !errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) {
					t.Fatalf("logical gate did not refuse incomplete alias generation: %v", err)
				}
			}
			permit, _, launch := prepareRealGateUpgradeSubmission(t, f)
			_, err := f.client.SubmitStagedWithGate(t.Context(), permit, launch, submission.SubmissionGate(f.owner.Store.Root), func(queueobservation.Observation) error {
				t.Error("a refused submission reached its staged commit")
				return nil
			})
			if !errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) || f.adds.Load() != 0 || permit.IsConsumed() {
				t.Fatalf("real gate admitted retained %s: adds=%d consumed=%t err=%v", kind, f.adds.Load(), permit.IsConsumed(), err)
			}
		})
	}
}
