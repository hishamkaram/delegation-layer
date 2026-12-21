package group

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type upgradeInspectionGuard func(context.Context, string, func() error) error

type upgradeInspectionStartGuard func(context.Context, string, func() error) error

func (g upgradeInspectionStartGuard) GuardDaemonStart(ctx context.Context, root string, start func() error) error {
	return g(ctx, root, start)
}

func (g upgradeInspectionGuard) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	return g(ctx, root, commit)
}

type upgradeInspectionHistoryRecord struct {
	controlfixture.ParentMigrationRecordFixture
	LegacyProcessStart       string                             `json:"legacy_process_start"`
	LegacyShutdownRequested  bool                               `json:"legacy_shutdown_requested"`
	LegacyShutdownDispatched bool                               `json:"legacy_shutdown_dispatched"`
	UpgradeGeneration        upgradeInspectionHistoryGeneration `json:"upgrade_generation"`
}

type upgradeInspectionHistoryGeneration struct {
	OperationID           string                      `json:"operation_id"`
	Root                  upgradeInspectionRoot       `json:"root"`
	Predecessor           supervisorref.SupervisorRef `json:"predecessor"`
	Mode                  string                      `json:"mode"`
	Target                supervisorref.SupervisorRef `json:"target"`
	LegacyBootID          string                      `json:"legacy_boot_id"`
	AcceptedStart         bool                        `json:"accepted_start"`
	SuccessorBootID       string                      `json:"successor_boot_id"`
	SuccessorPID          int                         `json:"successor_pid"`
	SuccessorProcessStart string                      `json:"successor_process_start"`
	Completed             bool                        `json:"completed"`
}

type upgradeInspectionRoot struct {
	Path   string `json:"path"`
	ID     string `json:"id"`
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

func TestUpgradeInspectionHistoricalSameTargetAThenBDoesNotBorrowBirth(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	a, b := writeSameTargetUpgradeInspectionHistory(t, f)
	assertHistoricalUpgradeInspectionReadOnly(t, f, a, b)
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(f.Store.Root, ".supervisor", "migration-history.json")
	privateBefore, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	err = pueue.WithExistingBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		return CompleteUpgradeInspectionWithLock(ctx, f.Store, pin, upgradestate.UpgradeOperationID(b.UpgradeGeneration.OperationID), client, upgradeInspectionGuard(allowedUpgradeInspectionCommit))
	})
	if err != nil {
		t.Fatal(err)
	}
	privateAfter, err := os.ReadFile(history)
	if err != nil || !bytes.Equal(privateBefore, privateAfter) {
		t.Fatalf("B inspection cleanup changed private history: %v", err)
	}
	present, matches, err := inspectiongroup.GroupHeadMatchesBinding(t.Context(), f.Store, f.Target)
	if err != nil || !present || !matches {
		t.Fatalf("current B did not complete its derived edge: %v", err)
	}
}

func assertHistoricalUpgradeInspectionReadOnly(t *testing.T, f controlfixture.ParentMigrationFixture, a, b upgradeInspectionHistoryRecord) {
	t.Helper()
	before := controlfixture.ParentMigrationTree(t, f.Store.Root)
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = pueue.WithExistingBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		observedA, _, observeErr := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(a.UpgradeGeneration.OperationID))
		if observeErr != nil {
			return observeErr
		}
		observedB, _, observeErr := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(b.UpgradeGeneration.OperationID))
		if observeErr != nil {
			return observeErr
		}
		if observedA.Target != observedB.Target || observedA.OperationID == observedB.OperationID || a.UpgradeGeneration.SuccessorPID == b.UpgradeGeneration.SuccessorPID || a.UpgradeGeneration.SuccessorProcessStart == b.UpgradeGeneration.SuccessorProcessStart {
			t.Fatal("fixture does not distinguish same-target native births")
		}
		_, eligible, targetErr := pueue.PrivateUpgradeInspectionTargetWithLock(ctx, pin, observedA.OperationID)
		if targetErr != nil || eligible {
			t.Fatalf("historical A borrowed B's native generation: eligible=%t err=%v", eligible, targetErr)
		}
		return nil
	})
	if err != nil || !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatalf("historical A changed current B: %v", err)
	}
}

// Exact historical data, not real process closure. The two records deliberately
// share a full target but retain different OP and successor birth identities.
func writeSameTargetUpgradeInspectionHistory(t *testing.T, f controlfixture.ParentMigrationFixture) (upgradeInspectionHistoryRecord, upgradeInspectionHistoryRecord) {
	t.Helper()
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	a := upgradeInspectionHistoryRecord{
		ParentMigrationRecordFixture: controlfixture.ParentMigrationRecordFixture{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(f.Legacy), Successor: controlfixture.ParentMigrationIdentity(f.Target), LegacyPID: 12345, LegacyStopped: true},
		LegacyProcessStart:           "fixture-old", LegacyShutdownRequested: true, LegacyShutdownDispatched: true,
		UpgradeGeneration: upgradeInspectionHistoryGeneration{OperationID: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Root: upgradeInspectionRoot{pin.Root(), pin.RootID(), pin.Device(), pin.Inode()}, Predecessor: f.Legacy, Mode: "operation_required", Target: f.Target, LegacyBootID: boot, AcceptedStart: true, SuccessorBootID: boot, SuccessorPID: 10001, SuccessorProcessStart: "fixture-A", Completed: true},
	}
	b := a
	b.Legacy = controlfixture.ParentMigrationIdentity(f.Target)
	b.LegacyPID, b.LegacyProcessStart = a.UpgradeGeneration.SuccessorPID, a.UpgradeGeneration.SuccessorProcessStart
	b.UpgradeGeneration.Predecessor = f.Target
	b.UpgradeGeneration.OperationID = "upgrade-v1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	b.UpgradeGeneration.SuccessorPID, b.UpgradeGeneration.SuccessorProcessStart = 10002, "fixture-B"
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(f.Store.Root, ".supervisor", "migration-history.json"), struct {
		SchemaVersion int                              `json:"schema_version"`
		Migrations    []upgradeInspectionHistoryRecord `json:"migrations"`
	}{task.SchemaVersion, []upgradeInspectionHistoryRecord{a, b}})
	return a, b
}

func allowedUpgradeInspectionCommit(_ context.Context, _ string, commit func() error) error {
	return commit()
}

// Canonical historical generation DATA plus finite, joined status commands.
// Actual daemon birth/Wait and full Gateway wiring are covered by the App case.
func TestUpgradeInspectionCompletesOnlyDerivedPreparedOrFreshEdge(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "prepared"}[prepared], func(t *testing.T) {
			testUpgradeInspectionDerivedEdge(t, prepared)
		})
	}
}

func testUpgradeInspectionDerivedEdge(t *testing.T, prepared bool) {
	t.Helper()
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	if prepared {
		if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target)); err != nil {
			t.Fatal(err)
		}
	}
	history := filepath.Join(f.Store.Root, ".supervisor", "migration-history.json")
	before, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = runUpgradeInspection(t, f, client, upgradeInspectionGuard(allowedUpgradeInspectionCommit)); err != nil {
			t.Fatal(err)
		}
	}
	present, matches, err := inspectiongroup.GroupHeadMatchesBinding(t.Context(), f.Store, f.Target)
	if err != nil || !present || !matches {
		t.Fatalf("completed edge not current: present=%t matches=%t err=%v", present, matches, err)
	}
	after, err := os.ReadFile(history)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("inspection completion rewrote private history: %v", err)
	}
}

func runUpgradeInspection(t *testing.T, f controlfixture.ParentMigrationFixture, client *pueue.Client, guard pueue.PrivateGenerationGuard) error {
	t.Helper()
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return pueue.WithExistingBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		return CompleteUpgradeInspectionWithLock(ctx, f.Store, pin, "", client, guard)
	})
}

func TestUpgradeInspectionRefusesUnsafeEvidenceBeforeWrites(t *testing.T) {
	for _, partition := range []string{"active foreign queue", "ended unproven inspection", "malformed root resource", "conflicting proposal", "recovery alias", "missing authority", "missing resident guard", "daemon exited after probe", "revoked commit"} {
		t.Run(partition, func(t *testing.T) {
			f, client := groupfixture.UnpreparedMigrationFixture(t)
			guard := pueue.PrivateGenerationGuard(upgradeInspectionGuard(allowedUpgradeInspectionCommit))
			guard, client = configureUpgradeInspectionRefusal(t, f, client, guard, partition)
			before := controlfixture.ParentMigrationTree(t, f.Store.Root)
			err := runUpgradeInspection(t, f, client, guard)
			if err == nil || !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
				t.Fatalf("unsafe inspection evidence acquired writes: partition=%s err=%v", partition, err)
			}
			if partition == "active foreign queue" && !maintenancepolicy.MaintenanceBusy(err) {
				t.Fatalf("active work lost pending classification: %v", err)
			}
			if partition != "active foreign queue" && partition != "ended unproven inspection" && maintenancepolicy.MaintenanceBusy(err) {
				t.Fatalf("hard evidence fault became pending: %v", err)
			}
		})
	}
}

func configureUpgradeInspectionRefusal(t *testing.T, f controlfixture.ParentMigrationFixture, client *pueue.Client, guard pueue.PrivateGenerationGuard, partition string) (pueue.PrivateGenerationGuard, *pueue.Client) {
	t.Helper()
	switch partition {
	case "active foreign queue", "ended unproven inspection", "malformed root resource":
		configureFreshInspectionBlocker(t, f, partition)
	case "conflicting proposal":
		other := f.Target
		other.ConfigDigest = taskdigest.ComputeSHA256([]byte("different unaccepted target"))
		if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, other)); err != nil {
			t.Fatal(err)
		}
	case "recovery alias":
		controlfixture.WriteContinuationAlias(t, f, f.Legacy)
	case "missing authority":
		if err := os.Remove(filepath.Join(f.Store.Root, ".supervisor", "daemon.identity.json")); err != nil {
			t.Fatal(err)
		}
	case "missing resident guard":
		guard = nil
	case "daemon exited after probe":
		if _, err := client.Snapshot(t.Context()); err != nil {
			t.Fatalf("initial endpoint probe did not succeed: %v", err)
		}
		// The caller's bound client remains, but the next actual control command
		// observes failure. No Start owner is lent to this completion path.
		options := f.Options
		options.Environment = append(options.Environment, "CONTROL_FIXTURE_UNAVAILABLE=1")
		options.DaemonStartGuard = upgradeInspectionStartGuard(func(context.Context, string, func() error) error {
			t.Error("derived inspection completion requested a fresh daemon Start")
			return os.ErrPermission
		})
		var err error
		client, err = pueue.NewClient(f.Target, options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	case "revoked commit":
		guard = upgradeInspectionGuard(func(context.Context, string, func() error) error {
			return errors.Join(context.Canceled, os.ErrPermission)
		})
	default:
		t.Fatal("unknown inspection refusal partition")
	}
	return guard, client
}

func TestUpgradeInspectionNoHeadIsReadOnlyAfterAuthorityValidation(t *testing.T) {
	f, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	client, err := pueue.NewClient(f.Target, f.Options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before := controlfixture.ParentMigrationTree(t, f.Store.Root)
	if err = runUpgradeInspection(t, f, client, upgradeInspectionGuard(allowedUpgradeInspectionCommit)); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatal("no-head completion created an inspection group")
	}
}

// An upgrade's inspection completion re-reads its generation inside the
// commit guard. When that re-read cannot prove the group head it relies on,
// the refusal is uncertain durability alone, never an identity mismatch, and
// nothing is written; once the proof clears, the same completion succeeds.
func TestUpgradeInspectionRecheckKeepsAFailedProofUncertain(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	fault := &oneShotDirectoryProof{}
	f.Store.SetFaultInjector(fault)
	armed := upgradeInspectionGuard(func(_ context.Context, _ string, commit func() error) error {
		fault.armed = true
		return commit()
	})
	before := controlfixture.ParentMigrationTree(t, f.Store.Root)
	err := runUpgradeInspection(t, f, client, armed)
	if fault.hits != 1 {
		t.Fatalf("recheck issued %d failed directory proofs, want 1", fault.hits)
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unproven generation recheck = %v, want uncertain durability alone", err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatal("unproven generation recheck wrote inspection records")
	}
	if err = runUpgradeInspection(t, f, client, upgradeInspectionGuard(allowedUpgradeInspectionCommit)); err != nil {
		t.Fatalf("completion after the proof cleared: %v", err)
	}
}

// oneShotDirectoryProof fails the first store directory proof issued while it
// is armed.
type oneShotDirectoryProof struct {
	faultfixture.BaseFaultInjector
	armed bool
	hits  int
}

func (f *oneShotDirectoryProof) OnDirBarrier(string) error {
	if !f.armed {
		return nil
	}
	f.armed = false
	f.hits++
	return errors.New("injected store directory proof failure")
}

// proposalReadProof fails each store directory proof issued while the
// inspection proposal transaction runs, and no other proof: the generation
// and head proofs before it succeed.
type proposalReadProof struct {
	faultfixture.BaseFaultInjector
	armed bool
	hits  int
}

func (f *proposalReadProof) OnDirBarrier(string) error {
	if !f.armed || !onProposalRead() {
		return nil
	}
	f.hits++
	return errors.New("injected proposal proof failure")
}

func onProposalRead() bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "/internal/inspection/group.groupMigrationSuccessors") {
			return true
		}
		if !more {
			return false
		}
	}
}

// A conflicting proposal refuses the upgrade only once the proposal read is
// proven: over a failed proof the upgrade reports uncertain durability alone
// and writes nothing; a healthy retry refuses the conflict.
func TestUpgradeInspectionConflictingProposalIsRefusedOnlyAfterItsProof(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	guard := pueue.PrivateGenerationGuard(upgradeInspectionGuard(allowedUpgradeInspectionCommit))
	guard, client = configureUpgradeInspectionRefusal(t, f, client, guard, "conflicting proposal")
	before := controlfixture.ParentMigrationTree(t, f.Store.Root)
	fault := &proposalReadProof{armed: true}
	f.Store.SetFaultInjector(fault)
	err := runUpgradeInspection(t, f, client, guard)
	f.Store.SetFaultInjector(nil)
	if fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflict over an unproven proposal = %v after %d failed proposal proofs; want uncertain durability alone", err, fault.hits)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatal("an unproven proposal read changed the migration tree")
	}
	err = runUpgradeInspection(t, f, client, guard)
	if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("conflict over a proven proposal = %v; want the evidence fault", err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatal("the refused upgrade changed the migration tree")
	}
}

// recoverEdgeOverFailedProposalProof prepares the legacy head's proposal of
// proposed, runs edge recovery with the proposal proof failing and requires
// uncertain durability alone with the migration tree unchanged. It returns
// the fixture for the healthy retry.
func recoverEdgeOverFailedProposalProof(t *testing.T, proposed func(supervisorref.SupervisorRef) supervisorref.SupervisorRef) (controlfixture.ParentMigrationFixture, *pueue.Client) {
	t.Helper()
	f, _, client := unpreparedRecoveryFixture(t)
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, proposed(f.Target))); err != nil {
		t.Fatal(err)
	}
	before := controlfixture.ParentMigrationTree(t, f.Store.Root)
	fault := &proposalReadProof{armed: true}
	f.Store.SetFaultInjector(fault)
	err := runUnpreparedRecoveryConsumer(t, f, client, "shared recovery")
	f.Store.SetFaultInjector(nil)
	if fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("recovery over unproven proposals = %v after %d failed proposal proofs; want uncertain durability alone", err, fault.hits)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
		t.Fatal("recovery over unproven proposals changed the migration tree")
	}
	return f, client
}

func recoveredEdgeComplete(t *testing.T, f controlfixture.ParentMigrationFixture) bool {
	t.Helper()
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy), supervisorgeneration.InspectionGroup(f.Store.RootID, f.Target))
	if err != nil {
		t.Fatal(err)
	}
	return complete
}

// Edge recovery completes on the head's proposals, so it completes no edge
// over an unproven one; a healthy retry completes the prepared edge.
func TestEdgeRecoveryCompletesOnlyOverAProvenProposal(t *testing.T) {
	f, client := recoverEdgeOverFailedProposalProof(t, func(target supervisorref.SupervisorRef) supervisorref.SupervisorRef { return target })
	if err := runUnpreparedRecoveryConsumer(t, f, client, "shared recovery"); err != nil || !recoveredEdgeComplete(t, f) {
		t.Fatalf("healthy recovery of the prepared edge = %v, complete=%t", err, recoveredEdgeComplete(t, f))
	}
}

// Edge recovery refuses an edge whose target has no proposal only once the
// proposals are proven; a healthy retry keeps the unprepared refusal.
func TestEdgeRecoveryRefusesOnlyOverProvenProposals(t *testing.T) {
	f, client := recoverEdgeOverFailedProposalProof(t, func(target supervisorref.SupervisorRef) supervisorref.SupervisorRef {
		target.ConfigDigest = taskdigest.ComputeSHA256([]byte("different unaccepted target"))
		return target
	})
	if err := runUnpreparedRecoveryConsumer(t, f, client, "shared recovery"); !errors.Is(err, grouprecord.ErrGroupMigrationRequired) || recoveredEdgeComplete(t, f) {
		t.Fatalf("healthy recovery without the target's proposal = %v, complete=%t; want the unprepared refusal", err, recoveredEdgeComplete(t, f))
	}
}
