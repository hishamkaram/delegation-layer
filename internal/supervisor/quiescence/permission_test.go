package quiescence_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// A transition acts on the human permission's generation match, so it has the
// private supervisor records proven first; the report reads the same records
// without a barrier and cannot fail on one.
func TestMaintenancePermissionGenerationIsProvenOnlyForATransition(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	store, seed, template := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	requireMaintenanceDispositionTest(t, err)
	request := *template
	request.TaskID = strings.Repeat("5", 32)
	initial := supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, ClientExecutable: "/installed/A/pueue", DaemonExecutable: "/installed/A/pueued", ConfigPath: supervisorroot.ConfigPath(store.Root), ConfigDigest: taskdigest.ComputeSHA256([]byte("A config")), ResolvedConfigSHA256: taskdigest.ComputeSHA256([]byte("A resolved")), Endpoint: "unix:" + filepath.Join(store.Root, "A.sock"), ObservedVersion: pueuefixture.FixtureVersion}
	meta.TaskID = request.TaskID
	meta.SpecSHA256 = ""
	meta.SupervisorConfig = initial
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), meta)
	requireMaintenanceDispositionTest(t, err)
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.PrepareSubmission(initial)
	requireMaintenanceDispositionTest(t, err)
	submit, err := permit.Record()
	requireMaintenanceDispositionTest(t, err)
	requireMaintenanceDispositionTest(t, errors.Join(permit.Consume(), permit.Release()))
	id := int64(7)
	observed := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: id, Binding: initial, Identity: queueprotocol.Identity{RootID: store.RootID, TaskID: td.TaskID, SpecSHA256: submit.SpecSHA256, MetaSHA256: submit.MetaSHA256, NumericTaskID: &id}}
	receipt, err := observed.Receipt()
	requireMaintenanceDispositionTest(t, err)
	requireMaintenanceDispositionTest(t, td.RecordSupervisorReceipt(*receipt))
	recordMaintenanceGhost(t, td)
	queue := taskdisposition.OperatorDispositionQueue{NumericTaskID: id, Label: receipt.Label, Ended: true}
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	requireMaintenanceDispositionTest(t, err)
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	requireMaintenanceDispositionTest(t, err)

	next := initial
	next.ClientExecutable, next.DaemonExecutable = "/installed/B/pueue", "/installed/B/pueued"
	next.ConfigDigest, next.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("B config")), taskdigest.ComputeSHA256([]byte("B resolved"))
	next.Endpoint = "unix:" + filepath.Join(store.Root, "B.sock")
	history := []any{map[string]any{"schema_version": task.SchemaVersion, "legacy": maintenanceDaemonIdentity(initial), "successor": maintenanceDaemonIdentity(next), "legacy_pid": 101, "legacy_stopped": true}}
	recordRuntimeUpgradeFence(t, store, next)
	base := filepath.Join(store.Root, ".supervisor")
	writeMaintenanceRecord(t, filepath.Join(base, "supervisor.identity.json"), map[string]any{"schema_version": task.SchemaVersion, "binding": next})
	writeMaintenanceRecord(t, filepath.Join(base, "daemon.identity.json"), maintenanceDaemonIdentity(next))
	writeMaintenanceRecord(t, filepath.Join(base, "migration-history.json"), map[string]any{"schema_version": task.SchemaVersion, "migrations": history})

	cleanup := supervisorcleanup.NewCleanup(nil, nil)
	label := receipt.Label
	jobs := []queuestatus.Job{{ID: id, Label: &label, State: queueprotocol.StateEnded, Group: "default"}}
	info, err := os.Stat(base)
	requireMaintenanceDispositionTest(t, err)
	restore := func() {
		if chmodErr := os.Chmod(base, info.Mode().Perm()); chmodErr != nil {
			t.Errorf("restore private supervisor directory permissions: %v", chmodErr)
		}
	}
	t.Cleanup(restore)
	// The barrier opens the directory for reading; record reads need only
	// search permission, so only the proof fails.
	requireMaintenanceDispositionTest(t, os.Chmod(base, 0o300))

	var assessment maintenancepolicy.MaintenanceAssessment
	var assessErr error
	requireMaintenanceDispositionTest(t, pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		assessment, assessErr = cleanup.AssessMaintenance(ctx, store, next, jobs)
		return nil
	}))
	if assessErr != nil || assessment.Readiness != "clear" {
		t.Fatalf("report over an unprovable generation = %+v, %v; a report issues no barrier", assessment, assessErr)
	}
	if err = quiescence.CheckMaintenanceQuiescence(t.Context(), store, next, jobs); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("transition accepted an unproven generation: %v", err)
	}
	// The migration scan of the same row reports the unproven generation as
	// its cause, never as a receipt that names another generation.
	requireMaintenanceDispositionTest(t, pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		assessment, assessErr = cleanup.AssessMaintenanceForTransition(ctx, store, next, jobs)
		return nil
	}))
	if !errors.Is(assessErr, prooferr.ErrUncertainDurability) || errors.Is(assessErr, grouprecord.ErrGroupMigrationRequired) || errors.Is(assessErr, grouprecord.ErrGroupMigrationBusy) || assessment.Readiness == "clear" {
		t.Fatalf("transition assessment over an unproven generation = %+v, %v; want uncertain durability, not a migration requirement or active work", assessment, assessErr)
	}
	restore()
	if err = quiescence.CheckMaintenanceQuiescence(t.Context(), store, next, jobs); err != nil {
		t.Fatalf("transition after the proof succeeds = %v", err)
	}

	requireEndedJobCleanupKeepsAFailedPermissionProofUncertain(t, cleanup, store, supervisorgeneration.InspectionGroup(store.RootID, next), jobs[0])
}

// requireEndedJobCleanupKeepsAFailedPermissionProofUncertain runs the
// migration cleanup of an ended row whose canonical closure is still pending.
// A failed permission proof is reported alone: pending closure is not active
// work beside a proof the retry repeats.
func requireEndedJobCleanupKeepsAFailedPermissionProofUncertain(t *testing.T, cleanup *supervisorcleanup.Cleanup, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, job queuestatus.Job) {
	t.Helper()
	inspect := func(fault taskdir.FaultInjector) error {
		store.SetFaultInjector(fault)
		defer store.SetFaultInjector(nil)
		var inspectErr error
		requireMaintenanceDispositionTest(t, pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
			inspectErr = cleanup.InspectEndedJob(ctx, store, legacy, job)
			return nil
		}))
		return inspectErr
	}
	counted := &nthDirectoryProof{fail: -1}
	if err := inspect(counted); err != nil {
		t.Fatalf("migration cleanup with an administrative settlement = %v", err)
	}
	if err := inspect(&nthDirectoryProof{fail: counted.seen}); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationBusy) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("migration cleanup over an unproven permission = %v; want uncertain durability alone", err)
	}
}

// nthDirectoryProof counts directory proofs and fails the one numbered fail.
type nthDirectoryProof struct {
	faultfixture.BaseFaultInjector
	fail int
	seen int
}

func (f *nthDirectoryProof) OnDirBarrier(string) error {
	f.seen++
	if f.seen == f.fail {
		return errors.New("injected final permission proof failure")
	}
	return nil
}
