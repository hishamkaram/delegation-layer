package group

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// The settled generation and finite control scripts are DATA/component inputs;
// they grant no native birth or process closure. Native restart has its own app
// consumer regression with an actual daemon and its sole Wait owner.
func unpreparedRecoveryFixture(t *testing.T) (controlfixture.ParentMigrationFixture, infrabinding.SavedBindingSource, *pueue.Client) {
	t.Helper()
	f, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	generationfixture.WriteGenerationGroup(t, f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy))
	client, err := pueue.NewClient(f.Target, f.Options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	return f, source, client
}

func recoveryGeneration(t *testing.T, ctx context.Context, f controlfixture.ParentMigrationFixture) supervisorgeneration.Generation {
	t.Helper()
	resolution, err := supervisorgeneration.ResolveGenerationWithLock(ctx, f.Store, f.Target)
	if err != nil || !resolution.GroupCleanupDue || resolution.Active != f.Target {
		t.Fatalf("stale completed generation was not retained: resolution=%+v err=%v", resolution, err)
	}
	return resolution
}

func TestUnpreparedInspectionRecoveryKeepsAdmissionAndContinuationBlocked(t *testing.T) {
	f, _, client := unpreparedRecoveryFixture(t)
	for _, consumer := range []string{"shared recovery", "inspection admission", "continuation successor"} {
		t.Run(consumer, func(t *testing.T) {
			before := controlfixture.ParentMigrationTree(t, f.Store.Root)
			err := runUnpreparedRecoveryConsumer(t, f, client, consumer)
			if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("unprepared edge lost honest migrate refusal: %v", err)
			}
			if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
				t.Fatal("shared consumer manufactured inspection preparation or completion")
			}
		})
	}
}

// runUnpreparedRecoveryConsumer runs one shared consumer of an unprepared
// inspection edge and returns its refusal.
func runUnpreparedRecoveryConsumer(t *testing.T, f controlfixture.ParentMigrationFixture, client *pueue.Client, consumer string) error {
	t.Helper()
	if consumer == "inspection admission" {
		return EnsureInspectionGroupWithMigrationContext(t.Context(), f.Store, client, time.Second, false)
	}
	return pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		if consumer == "shared recovery" {
			return supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, f.Store, recoveryGeneration(t, ctx, f))
		}
		ready, validateErr := supervisorcontinuation.RevalidateContinuationSuccessor(ctx, f.Store.Root, f.Target, openRecoveryMetadataStore)
		if ready != (supervisorref.SupervisorRef{}) {
			t.Fatal("unprepared continuation returned a ready successor")
		}
		return validateErr
	})
}

func openRecoveryMetadataStore(ctx context.Context, root string) (*taskdir.Store, error) {
	return taskdir.OpenExistingStoreMetadataContext(ctx, root, predicate.Default())
}

func TestUnpreparedInspectionContinuationCannotWarmReuse(t *testing.T) {
	f, source, _ := unpreparedRecoveryFixture(t)
	var routed, commands atomic.Int32
	f.Options.Observer = func(queueprotocol.CommandEvent) { commands.Add(1) }
	routing := controlfixture.SelectedControlRouting{Continuation: func(ctx context.Context, store *taskdir.Store, _ infralaunch.LaunchContext, actual infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		routed.Add(1)
		if actual != source {
			t.Fatal("continuation replaced its immutable saved source")
		}
		var resultErr error
		err := pueue.WithBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
			_, resultErr = supervisorcontinuation.RevalidateContinuationSuccessor(locked, store.Root, f.Target, openRecoveryMetadataStore)
			return resultErr
		})
		return infradisposition.Disposition{}, err
	}}
	before := controlfixture.ParentMigrationTree(t, f.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: f.Options, Routing: routing}).PrepareContinuation(t.Context(), f.Store, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("unprepared continuation returned warm client")))
	}
	if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, task.ErrEvidenceFault) || routed.Load() != 1 || commands.Load() != 0 {
		t.Fatalf("unprepared continuation bypassed repair: routes=%d commands=%d err=%v", routed.Load(), commands.Load(), err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatal("unprepared continuation changed admission or provider authority")
	}
}

func TestUnpreparedInspectionAlternateUsesExistingPreparationPath(t *testing.T) {
	for _, coordinator := range []bool{false, true} {
		name := "existing migration callback"
		if coordinator {
			name = "explicit migration coordinator"
		}
		t.Run(name, func(t *testing.T) {
			f, client := groupfixture.UnpreparedMigrationFixture(t)
			legacy := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy)
			alternate := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target)
			alternate.Supervisor.ConfigDigest = taskdigest.ComputeSHA256([]byte("unaccepted alternate proposal"))
			if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, legacy, alternate); err != nil {
				t.Fatal(err)
			}
			err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
				if coordinator {
					return MigrateInspectionSupervisorLocked(ctx, f.Store, client, time.Second)
				}
				return MigrateInspectionGroup(ctx, f.Store, client, time.Second, legacy)
			})
			if err != nil {
				t.Fatalf("valid alternate could not use existing fresh prepare: %v", err)
			}
			complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, legacy, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target))
			if err != nil || !complete {
				t.Fatalf("canonical selected alternate was not completed: complete=%t err=%v", complete, err)
			}
		})
	}
}

func TestUnpreparedInspectionRecoveryRetainsCanonicalJournalRules(t *testing.T) {
	for _, mode := range []string{"exact prepared", "exact completed", "exact alternate", "corrupt prepared", "corrupt unrelated alternate", "completed fork", "changed full head", "disconnected private lineage"} {
		t.Run(mode, func(t *testing.T) { testUnpreparedRecoveryJournalRule(t, mode) })
	}
}

func testUnpreparedRecoveryJournalRule(t *testing.T, mode string) {
	t.Helper()
	f, _, _ := unpreparedRecoveryFixture(t)
	legacy, target := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target)
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		resolution := configureRecoveryJournalRule(t, ctx, f, mode)
		before := controlfixture.ParentMigrationTree(t, f.Store.Root)
		resultErr := supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, f.Store, resolution)
		if invalidRecoveryJournalRule(mode) && !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
			t.Fatal("invalid journal was rewritten")
		}
		return resultErr
	})
	if invalidRecoveryJournalRule(mode) {
		want := task.ErrEvidenceFault
		if mode == "disconnected private lineage" {
			want = grouprecord.ErrGroupMigrationRequired
		}
		if !errors.Is(err, want) {
			t.Fatalf("invalid edge lost its canonical fault: want=%v err=%v", want, err)
		}
		if supervisorgeneration.IsUnpreparedInspectionMigration(err) {
			t.Fatalf("invalid edge acquired fresh-prepare classification: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, legacy, target)
	if err != nil || !complete {
		t.Fatalf("canonical prepared/completed edge did not recover: complete=%t err=%v", complete, err)
	}
}

func invalidRecoveryJournalRule(mode string) bool {
	return mode == "corrupt prepared" || mode == "corrupt unrelated alternate" || mode == "completed fork" || mode == "changed full head" || mode == "disconnected private lineage"
}

func configureRecoveryJournalRule(t *testing.T, ctx context.Context, f controlfixture.ParentMigrationFixture, mode string) supervisorgeneration.Generation {
	t.Helper()
	resolution := recoveryGeneration(t, ctx, f)
	legacy, target := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target)
	other := target
	other.Supervisor.ConfigDigest = taskdigest.ComputeSHA256([]byte("different journal target"))
	prepare := func(successor grouprecord.GroupRequestRecord) {
		if err := inspectiongroup.PrepareGroupMigration(ctx, f.Store, legacy, successor); err != nil {
			t.Fatal(err)
		}
	}
	complete := func(successor grouprecord.GroupRequestRecord) {
		if err := inspectiongroup.CompleteGroupMigration(ctx, f.Store, legacy, successor); err != nil {
			t.Fatal(err)
		}
	}
	switch mode {
	case "exact prepared":
		prepare(target)
	case "exact completed":
		prepare(target)
		complete(target)
	case "exact alternate":
		prepare(other)
		prepare(target)
	case "corrupt prepared":
		prepare(target)
		if err := os.WriteFile(filepath.Join(f.Store.Root, "inspection-group", "migration.json"), []byte("not-json\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "corrupt unrelated alternate":
		prepare(target)
		prepare(other)
		corruptRecoveryAlternate(t, f.Store.Root)
	case "completed fork":
		prepare(other)
		complete(other)
	case "changed full head":
		changed := legacy
		changed.Supervisor.ClientExecutable = target.Supervisor.ClientExecutable + "-other"
		controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(f.Store.Root, "inspection-group", "request.json"), changed)
	case "disconnected private lineage":
		resolution.Active = other.Supervisor
	default:
		t.Fatal("unknown journal rule")
	}
	return resolution
}

func TestUnpreparedInspectionHistoricalProposalUsesCurrentCompletedLineage(t *testing.T) {
	for _, coordinator := range []bool{false, true} {
		name := "existing callback"
		if coordinator {
			name = "explicit coordinator"
		}
		t.Run(name, func(t *testing.T) { testHistoricalInspectionProposal(t, coordinator) })
	}
}

func testHistoricalInspectionProposal(t *testing.T, coordinator bool) {
	t.Helper()
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	middle := f.Target
	middle.ConfigDigest = taskdigest.ComputeSHA256([]byte("completed intermediate private generation"))
	controlfixture.WriteContinuationGeneration(t, f, []controlfixture.ParentMigrationRecordFixture{
		{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(f.Legacy), Successor: controlfixture.ParentMigrationIdentity(middle), LegacyPID: 12345, LegacyStopped: true},
		{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(middle), Successor: controlfixture.ParentMigrationIdentity(f.Target), LegacyPID: 12346, LegacyStopped: true},
	})
	legacy := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy)
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, legacy, supervisorgeneration.InspectionGroup(f.Store.RootID, middle)); err != nil {
		t.Fatal(err)
	}
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		if coordinator {
			return MigrateInspectionSupervisorLocked(ctx, f.Store, client, time.Second)
		}
		return MigrateInspectionGroup(ctx, f.Store, client, time.Second, legacy)
	})
	if err != nil {
		t.Fatalf("historical accepted proposal wedged current canonical target: %v", err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, legacy, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target))
	if err != nil || !complete {
		t.Fatalf("historical proposal selected an obsolete private target: complete=%t err=%v", complete, err)
	}
}

type inspectionRecoveryCommitFault struct {
	faultfixture.BaseFaultInjector
	cause error
	hits  int
}

func (f *inspectionRecoveryCommitFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == "migration-complete.json" {
		f.hits++
		return f.cause
	}
	return nil
}

func TestUnpreparedInspectionPreparedRecoveryRetainsInterruptedCommit(t *testing.T) {
	f, _, _ := unpreparedRecoveryFixture(t)
	legacy, target := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target)
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, legacy, target); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("inspection completion directory barrier interrupted")
	fault := &inspectionRecoveryCommitFault{cause: failure}
	t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		resolution := recoveryGeneration(t, ctx, f)
		f.Store.SetFaultInjector(fault)
		commitErr := supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, f.Store, resolution)
		f.Store.SetFaultInjector(nil)
		if !errors.Is(commitErr, failure) || fault.hits != 1 {
			t.Fatalf("prepared completion hid its persistence error: hits=%d err=%v", fault.hits, commitErr)
		}
		if supervisorgeneration.IsUnpreparedInspectionMigration(commitErr) {
			t.Fatal("interrupted prepared write became fresh-prepare authority")
		}
		before := controlfixture.ParentMigrationTree(t, f.Store.Root)
		replayErr := supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, f.Store, resolution)
		if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
			t.Fatal("completed-edge recovery rewrote the canonical winner")
		}
		return replayErr
	})
	if err != nil {
		t.Fatal(err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, legacy, target)
	if err != nil || !complete {
		t.Fatalf("interrupted completion did not retain the exact winner: complete=%t err=%v", complete, err)
	}
}

func TestUnpreparedInspectionSameLogicalOtherPairRequiresSelectedPreparation(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	other := controlfixture.ParentMigrationPair(t, f, "other-installed-pair")
	if !supervisorref.SameSupervisorIdentity(other, f.Target) || other == f.Target {
		t.Fatal("fixture does not distinguish full pair from logical identity")
	}
	legacy := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy)
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, legacy, supervisorgeneration.InspectionGroup(f.Store.RootID, other)); err != nil {
		t.Fatal(err)
	}
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		before := controlfixture.ParentMigrationTree(t, f.Store.Root)
		sharedErr := supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, f.Store, recoveryGeneration(t, ctx, f))
		if !supervisorgeneration.IsUnpreparedInspectionMigration(sharedErr) ||
			supervisorgeneration.IsUnpreparedInspectionMigration(fmt.Errorf("wrapped: %w", sharedErr)) ||
			supervisorgeneration.IsUnpreparedInspectionMigration(errors.Join(sharedErr, task.ErrEvidenceFault)) {
			t.Fatalf("only the exact recovery result can authorize fresh preparation: %v", sharedErr)
		}
		if !errors.Is(sharedErr, grouprecord.ErrGroupMigrationRequired) || errors.Is(sharedErr, task.ErrEvidenceFault) || !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
			t.Fatalf("other full pair acquired shared completion authority: %v", sharedErr)
		}
		return MigrateInspectionSupervisorLocked(ctx, f.Store, client, time.Second)
	})
	if err != nil {
		t.Fatalf("explicit selected target could not prepare its exact full pair: %v", err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, legacy, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target))
	if err != nil || !complete {
		t.Fatalf("selected full target was not completed: complete=%t err=%v", complete, err)
	}
}

func TestUnpreparedInspectionAlreadyMigratedSourceCanAdvanceAgain(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	middle := f.Target
	middle.ConfigDigest = taskdigest.ComputeSHA256([]byte("earlier completed inspection generation"))
	controlfixture.WriteContinuationGeneration(t, f, []controlfixture.ParentMigrationRecordFixture{
		{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(f.Legacy), Successor: controlfixture.ParentMigrationIdentity(middle), LegacyPID: 12345, LegacyStopped: true},
		{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(middle), Successor: controlfixture.ParentMigrationIdentity(f.Target), LegacyPID: 12346, LegacyStopped: true},
	})
	legacy, source := supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, middle)
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, legacy, source); err != nil {
		t.Fatal(err)
	}
	if err := inspectiongroup.CompleteGroupMigration(t.Context(), f.Store, legacy, source); err != nil {
		t.Fatal(err)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), f.Store)
	if err != nil || !migrated || head != source {
		t.Fatalf("fixture has no prior completed inspection chain: migrated=%t err=%v", migrated, err)
	}
	err = pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		return MigrateInspectionSupervisorLocked(ctx, f.Store, client, time.Second)
	})
	if err != nil {
		t.Fatalf("unchanged source was mistaken for a new completed fork: %v", err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, source, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target))
	if err != nil || !complete {
		t.Fatalf("later exact inspection edge was not completed: complete=%t err=%v", complete, err)
	}
}

func TestUnpreparedInspectionFreshPrepareRequiresActualRootQuiescence(t *testing.T) {
	for _, blocker := range []string{"active foreign queue", "ended unproven inspection", "malformed root resource"} {
		t.Run(blocker, func(t *testing.T) {
			f, client := groupfixture.UnpreparedMigrationFixture(t)
			configureFreshInspectionBlocker(t, f, blocker)
			before := controlfixture.ParentMigrationTree(t, f.Store.Root)
			err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
				return MigrateInspectionSupervisorLocked(ctx, f.Store, client, time.Second)
			})
			if err == nil || !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
				t.Fatalf("nonquiescent root acquired inspection/private migration records: %v", err)
			}
			assertFreshInspectionBlocker(t, blocker, err)
		})
	}
}

func configureFreshInspectionBlocker(t *testing.T, f controlfixture.ParentMigrationFixture, blocker string) {
	t.Helper()
	switch blocker {
	case "active foreign queue":
		stamp := "2026-09-13T20:00:00.123456789Z"
		job := map[string]any{"id": 7, "created_at": stamp, "original_command": "foreign fixture", "command": "foreign fixture", "path": "/tmp", "envs": map[string]string{}, "group": "default", "dependencies": []int{}, "priority": 0, "label": nil, "status": map[string]any{"Running": map[string]any{"enqueued_at": stamp, "start": stamp}}}
		controlfixture.WriteContinuationFixtureRecord(t, f.Status, map[string]any{"tasks": map[string]any{"7": job}, "groups": map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}}})
	case "ended unproven inspection":
		data := supervisorrowfixture.CustodyCleanupFixture{Store: f.Store, Supervisor: f.Target, Legacy: supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy)}
		data.UnpreparedInspection(t, "b", 7, inspectioncontract.Binding{})
	case "malformed root resource":
		if err := os.MkdirAll(filepath.Join(f.Store.Root, "workspace-operations", strings.Repeat("c", 32)), 0o700); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown quiescence blocker")
	}
}

func assertFreshInspectionBlocker(t *testing.T, blocker string, cause error) {
	t.Helper()
	switch blocker {
	case "active foreign queue":
		if !errors.Is(cause, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
			t.Fatalf("actual active queue lost its blocker: %v", cause)
		}
	case "ended unproven inspection":
		var resource *maintenancepolicy.RuntimeMaintenanceError
		if !errors.As(cause, &resource) || resource.Kind != "inspection" {
			t.Fatalf("ended unproven inspection was not independently observed: %v", cause)
		}
	case "malformed root resource":
		var resource *maintenancepolicy.RuntimeMaintenanceError
		if maintenancepolicy.MaintenanceBusy(cause) || !errors.As(cause, &resource) || resource.Kind != "workspace_operation" || resource.ID != strings.Repeat("c", 32) || !errors.Is(cause, os.ErrNotExist) {
			t.Fatalf("malformed root resource lost its typed missing-evidence fault: %v", cause)
		}
	default:
		t.Fatal("unknown quiescence blocker")
	}
}

func corruptRecoveryAlternate(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "inspection-group"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "migration-") {
			if err := os.WriteFile(filepath.Join(root, "inspection-group", entry.Name()), []byte("not-json\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
