package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestMaintenanceGenerationMappingRetainsHistoricalTaskAcrossTwoDrains(t *testing.T) {
	root, bindings := generationfixture.New(t)
	for index, step := range []struct {
		edges   [][2]string
		current string
	}{
		{[][2]string{{"A", "B"}}, "B"},
		{[][2]string{{"A", "B"}, {"B", "C"}}, "C"},
	} {
		if index > 0 {
			requireMaintenanceProbeTest(t, os.Remove(bootstraprecord.Path(root)))
		}
		generationfixture.SeedHistory(t, root, bindings, step.edges, step.current)
		pin, err := controlpin.Read(t.Context(), root)
		requireMaintenanceProbeTest(t, err)
		err = WithExistingBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
			if _, beginErr := BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); beginErr != nil {
				return beginErr
			}
			matched, readErr := PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx, root, bindings["A"], bindings[step.current])
			if readErr != nil || !matched {
				t.Fatalf("historical task lost mapping during drain %d: %t %v", index+1, matched, readErr)
			}
			assertMaintenanceMappingPurposesUnchanged(t, ctx, root, bindings["A"])
			if matched, readErr = PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx, root, bindings["X"], bindings[step.current]); readErr == nil && matched {
				t.Fatal("unconnected generation admitted")
			}
			if matched, readErr = PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx, root, bindings["A"], bindings["X"]); readErr == nil && matched {
				t.Fatal("unpublished target admitted")
			}
			return nil
		})
		requireMaintenanceProbeTest(t, err)
	}
}

func TestMaintenanceProbeRequiresActualExistingEXAndMappingLease(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	if _, err := ProbeSavedPrivateMaintenanceWithLock(t.Context(), root, bindings["A"], Options{}, nil); err == nil {
		t.Fatal("probe accepted missing EX")
	}
	if _, err := PrivateSupervisorMaintenanceGenerationMatchesWithLock(t.Context(), root, bindings["A"], bindings["B"]); err == nil {
		t.Fatal("mapping accepted missing generation lease")
	}
	var escaped context.Context
	err := WithSupervisorLeaseContext(t.Context(), root, func(ctx context.Context) error {
		escaped = ctx
		matched, readErr := PrivateSupervisorMaintenanceGenerationMatchesWithLock(ctx, root, bindings["A"], bindings["B"])
		if readErr != nil || !matched {
			t.Fatalf("valid shared lease refused: %t %v", matched, readErr)
		}
		return nil
	})
	requireMaintenanceProbeTest(t, err)
	if _, err = PrivateSupervisorMaintenanceGenerationMatchesWithLock(escaped, root, bindings["A"], bindings["B"]); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("escaped lease: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err = WithExistingBootstrapLockContext(t.Context(), missing, func(ctx context.Context) error {
		_, probeErr := ProbeSavedPrivateMaintenanceWithLock(ctx, missing, supervisorref.SupervisorRef{}, Options{}, nil)
		return probeErr
	}); err == nil {
		t.Fatal("missing root accepted")
	}
	if _, err = os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("probe provisioned root")
	}
}

func requireMaintenanceProbeTest(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertMaintenanceMappingPurposesUnchanged(t *testing.T, ctx context.Context, root string, saved supervisorref.SupervisorRef) {
	t.Helper()
	for _, purpose := range []generationphase.Purpose{generationphase.General, generationphase.TaskRead} {
		if _, found, resolveErr := generationfacts.Resolve(ctx, root, saved, purpose); found || resolveErr == nil {
			t.Fatalf("generic/task read policy broadened: purpose=%v found=%t err=%v", purpose, found, resolveErr)
		}
	}
}

func TestMaintenanceHistoricalDifferentConfigDrainStopRefusesReusedNumericWrongLabel(t *testing.T) {
	fixture := newMaintenancePrivateFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	current, err := BindPrivate(ctx, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}})
	supervisorLeaseTestSettleClient(t, current, err)
	requireMaintenanceProbeTest(t, err)
	t.Cleanup(func() { requireMaintenanceProbeTest(t, current.Close()) })
	saved := current.Binding()
	saved.ConfigDigest = taskdigest.ComputeSHA256([]byte("retired logical config"))
	saved.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("retired resolved config"))
	saved.Endpoint = "unix:" + filepath.Join(fixture.StateRoot, "retired.sock")
	if supervisorref.SameSupervisorIdentity(saved, current.Binding()) {
		t.Fatal("fixture did not change logical config identity")
	}
	fixturefiles.WriteRecord(t, migrationhistory.Path(filepath.Dir(saved.ConfigPath)), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(saved), Successor: migration.ForBinding(current.Binding()), LegacyPID: 101, LegacyStopped: true}}})
	target := maintenanceTaskInRoot(t, fixture.StateRoot, saved)
	submit := createSubmission(t, target, saved)
	id := int64(7)
	identity := identityFromRecord(submit)
	identity.NumericTaskID = &id
	observed := queueobservation.Observation{Matched: true, State: protocol.StateQueued, Identity: identity, Binding: saved, NumericTaskID: id}
	receipt, err := observed.Receipt()
	requireMaintenanceProbeTest(t, err)
	requireMaintenanceProbeTest(t, target.taskDir.RecordSupervisorReceipt(*receipt))
	other := strings.Repeat("9", 32)
	if other == submit.TaskID {
		other = strings.Repeat("8", 32)
	}
	fixturefiles.WriteBytes(t, filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "test-status.json"), queuefixture.StatusPayload(t, map[string]any{"7": queuefixture.StatusJob(7, "delegate:"+submit.RootID+":"+other, map[string]any{"Queued": map[string]any{"enqueued_at": queuefixture.StatusTime}})}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}}))
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	fixturefiles.WriteBytes(t, filepath.Join(base, "test-record-kill"), nil)
	pin, err := controlpin.Read(ctx, fixture.StateRoot)
	requireMaintenanceProbeTest(t, err)
	var mapped *Client
	err = WithExistingBootstrapLockContext(ctx, fixture.StateRoot, func(locked context.Context) error {
		if _, beginErr := BeginPrivateUpgradeWithLock(locked, pin, upgradestate.UpgradeOperationRequired, current.options); beginErr != nil {
			return beginErr
		}
		var probeErr error
		mapped, probeErr = ProbeSavedPrivateMaintenanceWithLock(locked, fixture.StateRoot, saved, current.options, func(context.Context) (string, string, error) { return fixture.ClientPath, fixture.DaemonPath, nil })
		return probeErr
	})
	requireMaintenanceProbeTest(t, err)
	if mapped == nil {
		t.Fatal("historical Drain probe returned no task control handle")
	}
	t.Cleanup(func() { requireMaintenanceProbeTest(t, mapped.Close()) })
	if mapped.Binding() != saved || mapped.RuntimeBinding() != current.Binding() {
		t.Fatal("control did not preserve saved task and exact current generation")
	}
	stop, err := target.taskDir.PrepareStop(strings.Repeat("7", 32), "user", time.Time{})
	requireMaintenanceProbeTest(t, err)
	t.Cleanup(func() { requireMaintenanceProbeTest(t, stop.Release()) })
	result, err := mapped.Stop(ctx, stop)
	if !errors.Is(err, protocol.ErrUnknown) || result.Matched || result.Attempted {
		t.Fatalf("different-identity retired task mutated numeric collision: %+v %v", result, err)
	}
	if _, err = os.Stat(filepath.Join(base, "test-kill-task-id")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove/kill side effect recorded: %v", err)
	}
}

func maintenanceTaskInRoot(t *testing.T, root string, saved supervisorref.SupervisorRef) *taskFixture {
	t.Helper()
	source := newTaskFixture(t, saved)
	request, meta, err := source.taskDir.PreparedRecords()
	requireMaintenanceProbeTest(t, err)
	brief, err := source.taskDir.ReadBrief()
	requireMaintenanceProbeTest(t, err)
	store, err := taskdir.InitStore(root)
	requireMaintenanceProbeTest(t, err)
	t.Cleanup(func() { requireMaintenanceProbeTest(t, store.Close()) })
	request.RootID = store.RootID
	meta.RootID = store.RootID
	meta.SpecSHA256 = ""
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	requireMaintenanceProbeTest(t, err)
	t.Cleanup(func() { requireMaintenanceProbeTest(t, td.Close()) })
	return &taskFixture{store: store, taskDir: td}
}

func newMaintenancePrivateFixture(t *testing.T) supervisorfixture.Paths {
	t.Helper()
	base := testsupport.CanonicalTemp(t)
	store, err := taskdir.InitStore(filepath.Join(base, "state"))
	requireMaintenanceProbeTest(t, err)
	t.Cleanup(func() { requireMaintenanceProbeTest(t, store.Close()) })
	fixture := supervisorfixture.Install(t, base, store.Root)
	return fixture
}
