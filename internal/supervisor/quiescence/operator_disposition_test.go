package quiescence_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestOperatorDispositionSurvivesTwoDifferentGenerationMaintenanceAssessments(t *testing.T) {
	store, seed, template := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	requireMaintenanceDispositionTest(t, err)
	request := *template
	request.TaskID = strings.Repeat("4", 32)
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
	before, err := os.ReadFile(filepath.Join(td.Dir, "operator-disposition.json"))
	requireMaintenanceDispositionTest(t, err)
	cleanup := supervisorcleanup.NewCleanup(nil, nil)
	current := initial
	history := []any{}
	label := receipt.Label
	jobs := []queuestatus.Job{{ID: id, Label: &label, State: queueprotocol.StateEnded, Group: "default"}}
	for _, name := range []string{"B", "C"} {
		next := initial
		next.ClientExecutable = "/installed/" + name + "/pueue"
		next.DaemonExecutable = "/installed/" + name + "/pueued"
		next.ConfigDigest = taskdigest.ComputeSHA256([]byte(name + " config"))
		next.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte(name + " resolved"))
		next.Endpoint = "unix:" + filepath.Join(store.Root, name+".sock")
		history = append(history, map[string]any{"schema_version": task.SchemaVersion, "legacy": maintenanceDaemonIdentity(current), "successor": maintenanceDaemonIdentity(next), "legacy_pid": 101 + len(history), "legacy_stopped": true})
		recordRuntimeUpgradeFence(t, store, next)
		writeMaintenanceRecord(t, filepath.Join(store.Root, ".supervisor", "supervisor.identity.json"), map[string]any{"schema_version": task.SchemaVersion, "binding": next})
		writeMaintenanceRecord(t, filepath.Join(store.Root, ".supervisor", "daemon.identity.json"), maintenanceDaemonIdentity(next))
		writeMaintenanceRecord(t, filepath.Join(store.Root, ".supervisor", "migration-history.json"), map[string]any{"schema_version": task.SchemaVersion, "migrations": history})
		err = pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
			assessment, checkErr := cleanup.AssessMaintenance(ctx, store, next, jobs)
			if checkErr != nil || assessment.Readiness != "clear" {
				t.Fatalf("unchanged permission blocked next %s handoff: %+v %v", name, assessment, checkErr)
			}
			return nil
		})
		requireMaintenanceDispositionTest(t, err)
		after, readErr := os.ReadFile(filepath.Join(td.Dir, "operator-disposition.json"))
		if readErr != nil || !bytes.Equal(before, after) {
			t.Fatal("handoff rewrote immutable human permission")
		}
		proof, readErr := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
		if readErr != nil || proof.Proof != nil {
			t.Fatal("maintenance granted generic native closure")
		}
		plan, cleanupErr := cleanup.AuthorizeSuccessfulCleanup(t.Context(), store.Root, next, jobs)
		if cleanupErr != nil || len(plan.RemoveIDs) != 0 {
			t.Fatalf("settlement granted row deletion: %+v %v", plan, cleanupErr)
		}
		current = next
	}
	if _, err = guardianclosure.ReadClosureProof(t.Context(), td); !errors.Is(err, guardianclosure.ErrProofPending) {
		t.Fatalf("settlement fabricated lifetime proof: %v", err)
	}
	// Independent active work still blocks the entire root.
	jobs = append(jobs, queuestatus.Job{ID: 8, State: queueprotocol.StateRunning})
	if err = quiescence.CheckMaintenanceQuiescence(t.Context(), store, current, jobs); !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
		t.Fatalf("per-task permission overrode other work: %v", err)
	}
}

func recordMaintenanceGhost(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	boot, err := bootid.Current()
	requireMaintenanceDispositionTest(t, err)
	self, err := processwatch.ObserveProcess(os.Getpid())
	requireMaintenanceDispositionTest(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	requireMaintenanceDispositionTest(t, err)
	defer func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	deadline := time.Now().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "maintenance-ghost", BootID: boot, Deadline: deadline})
	requireMaintenanceDispositionTest(t, err)
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "maintenance-ghost", BootID: boot, Deadline: deadline})
	requireMaintenanceDispositionTest(t, err)
	_, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	requireMaintenanceDispositionTest(t, err)
}

func maintenanceDaemonIdentity(binding supervisorref.SupervisorRef) map[string]any {
	return map[string]any{"executable": binding.DaemonExecutable, "executable_identity": binding.ExecutableIdentity, "config_path": binding.ConfigPath, "config_digest": binding.ConfigDigest, "resolved_config_sha256": binding.ResolvedConfigSHA256, "endpoint": binding.Endpoint}
}

func writeMaintenanceRecord(t *testing.T, path string, record any) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	requireMaintenanceDispositionTest(t, err)
	requireMaintenanceDispositionTest(t, os.WriteFile(path, data, 0o600))
}

func requireMaintenanceDispositionTest(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
