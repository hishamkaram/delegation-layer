package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func coldUpgradeFixture(t *testing.T) (generationGuardFixture, *coldUpgradeWaitOwner, upgradestate.PrivateUpgradeObservation) {
	t.Helper()
	f, _, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	f.client.options.ControlOwnerExecutable = ""
	f.client.options.DaemonStartGuard = allowDaemonStartForTest{}
	owner := &coldUpgradeWaitOwner{}
	owner.legacy = daemonWaitOwnerFunc(func(string, int, <-chan struct{}) error { return nil })
	f.client.options.DaemonWaitOwner = owner
	f.client.options.PrivateMigrationAuthorizer = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		for _, job := range jobs {
			if job.State != protocol.StateEnded {
				return ErrPrivateSupervisorMigrationBusy
			}
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Join(f.base, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.base, "data", "state.json"), []byte(`{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := range owner.Count() {
			if !joinDaemonWait(t, owner.Done(i)) {
				t.Error("cold fixture actual Wait did not finish")
			}
		}
	})
	return f, owner, accepted
}

func TestUpgradeColdPredecessorUnknownBirthDoesNotAdoptReadyEndpoint(t *testing.T) {
	f, _, accepted := coldUpgradeFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.base, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.client.options.DaemonStartGuard = daemonStartGuardFunc(func(context.Context, string, func() error) error {
		t.Fatal("unknown accepted birth launched again")
		return protocol.ErrBinding
	})
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		before, found, readErr := drainread.Read(pin, accepted.OperationID)
		if readErr != nil || !found {
			return errors.Join(protocol.ErrBinding, readErr)
		}
		unknown := before
		unknown.PredecessorStart = drainrecord.PredecessorStart{Version: 1, BootID: boot}
		if writeErr := replacePrivateUpgrade(ctx, pin, before, unknown, f.client.options); writeErr != nil {
			return writeErr
		}
		bytesBefore := fixturefiles.Read(t, bootstraprecord.Path(f.root))
		observed, advanceErr := AdvancePrivateUpgradeDrainWithLock(ctx, pin, accepted.OperationID, f.client.options)
		var refusal *upgradestate.PrivateUpgradeError
		if !errors.As(advanceErr, &refusal) || refusal.ReasonCode != "predecessor_birth_unknown" || observed.Phase != upgradestate.UpgradeDraining {
			t.Fatalf("ready endpoint adopted unknown Start: %+v err=%v", observed, advanceErr)
		}
		if !bytes.Equal(bytesBefore, fixturefiles.Read(t, bootstraprecord.Path(f.root))) {
			t.Fatal("unknown Start observation changed retained drain")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeColdPredecessorReceiptCannotBeRewoundOrRebound(t *testing.T) {
	f, _, accepted := coldUpgradeFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		before, _, readErr := drainread.Read(pin, accepted.OperationID)
		if readErr != nil {
			return readErr
		}
		unknown := before
		unknown.PredecessorStart = drainrecord.PredecessorStart{Version: 1, BootID: boot}
		if writeErr := replacePrivateUpgrade(ctx, pin, before, unknown, f.client.options); writeErr != nil {
			return writeErr
		}
		if writeErr := replacePrivateUpgrade(ctx, pin, unknown, before, f.client.options); !errors.Is(writeErr, protocol.ErrBinding) {
			t.Fatalf("ordinary progress erased acceptance: %v", writeErr)
		}
		born := unknown
		born.PredecessorStart.PID, born.PredecessorStart.ProcessStart = 123, "immutable-recorded-birth"
		if writeErr := replacePrivateUpgrade(ctx, pin, unknown, born, f.client.options); writeErr != nil {
			return writeErr
		}
		changed := born
		changed.PredecessorStart.PID++
		if writeErr := replacePrivateUpgrade(ctx, pin, born, changed, f.client.options); !errors.Is(writeErr, protocol.ErrBinding) {
			t.Fatalf("ordinary progress rebound birth: %v", writeErr)
		}
		advanced := born
		advanced.Phase = upgradestate.UpgradeAwaitingInstallation
		if writeErr := replacePrivateUpgrade(ctx, pin, born, advanced, f.client.options); writeErr != nil {
			return writeErr
		}
		changed = advanced
		changed.PredecessorStart = drainrecord.PredecessorStart{}
		if writeErr := replacePrivateUpgrade(ctx, pin, advanced, changed, f.client.options); !errors.Is(writeErr, protocol.ErrBinding) {
			t.Fatalf("advanced drain erased receipt: %v", writeErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeColdPredecessorPreflightRefusalsNeverAcceptStart(t *testing.T) {
	for _, kind := range []string{"missing-pair", "runnable-restore", "corrupt-restore", "rowless-native-claim", "custody"} {
		t.Run(kind, func(t *testing.T) {
			f, owner, accepted := coldUpgradeFixture(t)
			configureColdUpgradeRefusal(t, f, kind)
			pin, err := controlpin.Read(t.Context(), f.root)
			if err != nil {
				t.Fatal(err)
			}
			before := fixturefiles.Read(t, bootstraprecord.Path(f.root))
			err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
				_, advanceErr := AdvancePrivateUpgradeDrainWithLock(ctx, pin, accepted.OperationID, f.client.options)
				return advanceErr
			})
			if err == nil || owner.Count() != 0 {
				t.Fatalf("blocked preflight accepted Start: starts=%d err=%v", owner.Count(), err)
			}
			if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(f.root))) {
				t.Fatal("blocked preflight consumed acceptance")
			}
		})
	}
}

func configureColdUpgradeRefusal(t *testing.T, f generationGuardFixture, kind string) {
	t.Helper()
	state := filepath.Join(f.base, "data", "state.json")
	switch kind {
	case "missing-pair":
		if err := os.Remove(f.client.Binding().DaemonExecutable); err != nil {
			t.Fatal(err)
		}
	case "runnable-restore":
		data, err := os.ReadFile("testdata/status-4.0.4-queued.json")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(state, data, 0o600); err != nil {
			t.Fatal(err)
		}
	case "corrupt-restore":
		if err := os.WriteFile(state, []byte("invalid native state"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "rowless-native-claim":
		f.client.options.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			return ErrPrivateSupervisorMigrationBusy
		}
	case "custody":
		f.client.options.DaemonWaitOwner = &coldUpgradeRefusedCustodyOwner{}
	}
}

type coldUpgradeRefusedCustodyOwner struct{ coldUpgradeWaitOwner }

func (*coldUpgradeRefusedCustodyOwner) RequireRootDaemonWaitQuiescence(context.Context, string) error {
	return protocol.ErrUnknown
}

func TestUpgradeColdPredecessorFinalValidationRefusalRollsBackUnstarted(t *testing.T) {
	f, owner, accepted := coldUpgradeFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	guardCalls := 0
	f.client.options.DaemonStartGuard = daemonStartGuardFunc(func(_ context.Context, _ string, start func() error) error {
		guardCalls++
		path := filepath.Join(f.base, "data", "state.json")
		if writeErr := os.WriteFile(path, []byte("{\"tasks\":{},\"groups\":{}}\n"), 0o600); writeErr != nil {
			return writeErr
		}
		return start()
	})
	before := fixturefiles.Read(t, bootstraprecord.Path(f.root))
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		_, advanceErr := AdvancePrivateUpgradeDrainWithLock(ctx, pin, accepted.OperationID, f.client.options)
		return advanceErr
	})
	var refusal *upgradestate.PrivateUpgradeError
	if !errors.As(err, &refusal) || refusal.ReasonCode != "predecessor_restore_changed" || guardCalls != 1 || owner.Count() != 0 {
		t.Fatalf("source replacement did not refuse inside actual guard before Start: calls=%d starts=%d err=%v", guardCalls, owner.Count(), err)
	}
	if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(f.root))) {
		t.Fatal("definite unstarted validation refusal exhausted the drain")
	}
}

func TestUpgradeColdPredecessorAcceptanceFaultCannotLaunch(t *testing.T) {
	f, owner, accepted := coldUpgradeFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("acceptance durability result lost")
	f.client.options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, _ string, commit func() error) error {
		before, found, readErr := drainread.Read(pin, accepted.OperationID)
		if readErr != nil || !found {
			return errors.Join(protocol.ErrBinding, readErr)
		}
		writeErr := commit()
		winner, present, readErr := drainread.Read(pin, accepted.OperationID)
		if readErr != nil || !present {
			return errors.Join(writeErr, protocol.ErrBinding, readErr)
		}
		if !before.PredecessorStart.Accepted() && winner.PredecessorStart.Accepted() {
			return errors.Join(writeErr, fault)
		}
		return writeErr
	})
	before := fixturefiles.Read(t, bootstraprecord.Path(f.root))
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		_, advanceErr := AdvancePrivateUpgradeDrainWithLock(ctx, pin, accepted.OperationID, f.client.options)
		return advanceErr
	})
	if !errors.Is(err, fault) || owner.Count() != 0 {
		t.Fatalf("ambiguous acceptance write launched a child or erased fault: starts=%d err=%v", owner.Count(), err)
	}
	if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(f.root))) {
		t.Fatal("still-live proven-unstarted acceptance did not restore the exact prior drain")
	}
}

func TestUpgradeColdPredecessorCancellationAfterStartRetainsBirth(t *testing.T) {
	f, owner, accepted := coldUpgradeFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.client.options.DaemonStartGuard = daemonStartGuardFunc(func(_ context.Context, _ string, start func() error) error {
		startErr := start()
		cancel()
		return startErr
	})
	err = WithExistingBootstrapLockContext(ctx, f.root, func(locked context.Context) error {
		_, advanceErr := AdvancePrivateUpgradeDrainWithLock(locked, pin, accepted.OperationID, f.client.options)
		return advanceErr
	})
	if err == nil || owner.Count() != 1 {
		t.Fatalf("canceled Start lost actual child ownership: starts=%d err=%v", owner.Count(), err)
	}
	record, found, readErr := drainread.Read(pin, accepted.OperationID)
	if readErr != nil || !found || record.PredecessorStart.PID <= 0 || record.PredecessorStart.ProcessStart == "" {
		t.Fatalf("cancellation erased durable before-reap birth: %+v found=%t err=%v", record.PredecessorStart, found, readErr)
	}
}

func TestUpgradeRecoveredMigrationCannotCaptureAnotherProcess(t *testing.T) {
	const boot = "linux:01234567-89ab-cdef-0123-456789abcdef"
	birth := drainrecord.PredecessorStart{Version: 1, BootID: boot, PID: 123, ProcessStart: "recorded-born-predecessor"}
	migration := migrationrecord.Record{LegacyPID: birth.PID, LegacyProcessStart: birth.ProcessStart}
	migration.UpgradeGeneration.LegacyBootID = boot
	if err := drainrecord.ValidateRecoveredPredecessor(birth, migration); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*migrationrecord.Record){
		func(record *migrationrecord.Record) { record.LegacyPID++ },
		func(record *migrationrecord.Record) { record.LegacyProcessStart += "-reused" },
		func(record *migrationrecord.Record) {
			record.UpgradeGeneration.LegacyBootID = "linux:ffffffff-89ab-cdef-0123-456789abcdef"
		},
	} {
		other := migration
		mutate(&other)
		if err := drainrecord.ValidateRecoveredPredecessor(birth, other); !errors.Is(err, protocol.ErrBinding) {
			t.Fatalf("migration captured another recovered incarnation: %v", err)
		}
	}
}

func TestUpgradeColdPredecessorBornFailureNeverReacceptsStart(t *testing.T) {
	for _, kind := range []string{"boot-changed", "boot-unknown", "process-dead", "wait-closed"} {
		t.Run(kind, func(t *testing.T) { testColdUpgradeBornRefusal(t, kind) })
	}
}

func testColdUpgradeBornRefusal(t *testing.T, kind string) {
	t.Helper()
	f, owner, accepted := coldUpgradeFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	birth, reason := exhaustedColdUpgradeReceipt(t, kind)
	if kind == "wait-closed" {
		f.client.options.DaemonWaitOwner = &coldUpgradeClosedWaitOwner{}
	}
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		drain, _, readErr := drainread.Read(pin, accepted.OperationID)
		if readErr != nil {
			return readErr
		}
		// Durable prior-start fixture: its byte-valid receipt represents
		// already completed acceptance and birth from an earlier invocation.
		drain.PredecessorStart = birth
		if writeErr := writePrivateUpgrade(f.root, drain, true); writeErr != nil {
			return writeErr
		}
		before := fixturefiles.Read(t, bootstraprecord.Path(f.root))
		_, advanceErr := AdvancePrivateUpgradeDrainWithLock(ctx, pin, accepted.OperationID, f.client.options)
		var refusal *upgradestate.PrivateUpgradeError
		if !errors.As(advanceErr, &refusal) || refusal.ReasonCode != reason || owner.Count() != 0 {
			t.Fatalf("exhausted receipt was replayed or misclassified: starts=%d err=%v", owner.Count(), advanceErr)
		}
		if !bytes.Equal(before, fixturefiles.Read(t, bootstraprecord.Path(f.root))) {
			t.Fatal("exhausted receipt changed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func exhaustedColdUpgradeReceipt(t *testing.T, kind string) (drainrecord.PredecessorStart, string) {
	t.Helper()
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	receipt := drainrecord.PredecessorStart{Version: 1, BootID: boot, PID: self.PID(), ProcessStart: self.StartToken()}
	switch kind {
	case "boot-changed":
		receipt.BootID = boot[:len(boot)-1] + "0"
		if bootid.Compare(boot, receipt.BootID) == bootid.Same {
			receipt.BootID = boot[:len(boot)-1] + "1"
		}
		return receipt, "predecessor_boot_changed"
	case "boot-unknown":
		receipt.BootID = "darwin:boot-session:01234567-89ab-cdef-0123-456789abcdef"
		if bootid.Compare(boot, receipt.BootID) != bootid.Unknown {
			receipt.BootID = "linux:01234567-89ab-cdef-0123-456789abcdef"
		}
		return receipt, "predecessor_boot_unknown"
	case "process-dead":
		closed := closedColdUpgradeProcess(t)
		receipt.PID, receipt.ProcessStart = closed.PID(), closed.StartToken()
		return receipt, "predecessor_not_ready"
	case "wait-closed":
		return receipt, "predecessor_wait_closed"
	default:
		t.Fatalf("unknown receipt fixture %q", kind)
		return receipt, ""
	}
}

// Capture an actual native birth before its sole Wait, then retain that exact
// closed incarnation. Mutating native token text can produce an invalid token
// rather than a different or closed process, especially on macOS.
func closedColdUpgradeProcess(t *testing.T) processidentity.ProcessRef {
	t.Helper()
	executable := filepath.Join(t.TempDir(), "closed-predecessor")
	supervisorfixture.WriteExecutable(t, executable, "#!/bin/sh\nexit 0\n")
	command := exec.Command(executable)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	birth, birthErr := processwatch.ObserveStartedProcess(command.Process.Pid)
	waitErr := command.Wait() // Always join the successful Start, including observation failure.
	if err := errors.Join(birthErr, waitErr); err != nil {
		t.Fatal(err)
	}
	if err := processidentity.ValidateProcessIdentityForHost(birth); err != nil {
		t.Fatal(err)
	}
	return birth
}

type coldUpgradeClosedWaitOwner struct{ coldUpgradeWaitOwner }

func (*coldUpgradeClosedWaitOwner) ObserveDaemonWait(context.Context, string, processidentity.ProcessRef) (bool, bool, error) {
	return true, true, nil
}

func TestUpgradePredecessorSubjectRequiresExistingEX(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	expected, found, err := upgradeview.Observe(t.Context(), pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found {
		t.Fatalf("fixture operation unavailable: %v", err)
	}
	before := fixturefiles.Tree(t, f.root)
	diagnostic, err := ReadPrivateUpgradeDiagnosticWithLock(t.Context(), pin, expected)
	if !errors.Is(err, protocol.ErrBinding) || diagnostic.Fault != upgradediagnostic.LeaseUnavailable || diagnostic.PredecessorShutdown != nil {
		t.Fatalf("unlocked canonical read succeeded: %+v err=%v", diagnostic, err)
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

func TestUpgradePredecessorSubjectSharesOrdinaryDiagnostic(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	expected, found, err := upgradeview.Observe(t.Context(), pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found {
		t.Fatalf("fixture operation unavailable: %v", err)
	}
	ordinary, err := ReadPrivateUpgradeDiagnostic(t.Context(), pin, expected)
	if err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, f.root)
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		subject, readErr := ReadPrivateUpgradePredecessorSubjectWithLock(ctx, pin, expected)
		if readErr != nil {
			return readErr
		}
		if subject.Observation != expected || subject.ClientExecutable != pending.UpgradeGeneration.Target.ClientExecutable || subject.DaemonExecutable != pending.UpgradeGeneration.Target.DaemonExecutable {
			t.Fatal("subject lost its exact binding or recorded pair")
		}
		want := subject
		want.Diagnostic = ordinary
		if !subject.Equal(want) {
			t.Fatal("ordinary and locked canonical diagnostic disagree")
		}
		again, readErr := ReadPrivateUpgradePredecessorSubjectWithLock(ctx, pin, expected)
		if readErr != nil {
			return readErr
		}
		if !subject.Equal(again) {
			t.Fatal("equivalent separately allocated receipt snapshots differ")
		}
		assertUpgradePredecessorSubjectComparison(t, subject, again)
		wrong := expected
		wrong.OperationID = "upgrade-v1:ffffffffffffffffffffffffffffffff"
		diagnostic, readErr := ReadPrivateUpgradeDiagnosticWithLock(ctx, pin, wrong)
		if !errors.Is(readErr, upgradestate.ErrPrivateUpgradeOperation) || diagnostic.Fault != upgradediagnostic.OperationChanged || diagnostic.PredecessorShutdown != nil {
			t.Fatalf("changed OP became a fact: %+v err=%v", diagnostic, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

func assertUpgradePredecessorSubjectComparison(t *testing.T, subject, again upgradediagnostic.PredecessorSubject) {
	t.Helper()
	changed := again
	changed.Observation.Predecessor.ClientExecutable += "-different"
	if subject.Equal(changed) {
		t.Fatal("saved predecessor binding was omitted from comparison")
	}
	changed = again
	changed.ClientExecutable += "-different"
	if subject.Equal(changed) {
		t.Fatal("recorded transport was omitted from comparison")
	}
	changed = again
	changed.Diagnostic.Migration = upgradediagnostic.MigrationUnknown
	if subject.Equal(changed) {
		t.Fatal("diagnostic stage was omitted from comparison")
	}
}

// The source owner retains both the pending meaning and independent faults.
// Migration may not add another authority/error leaf to an upgrade Wait result.
type upgradeWaitSourceError struct {
	identity *int
	cause    error
}

func (*upgradeWaitSourceError) Error() string              { return "fixture Wait observation" }
func (e *upgradeWaitSourceError) Unwrap() error            { return e.cause }
func (e *upgradeWaitSourceError) waitSourceIdentity() *int { return e.identity }

func upgradeUnclosedMigrationFixture(t *testing.T, dispatched bool) (generationGuardFixture, migrationrecord.Record) {
	t.Helper()
	f, pin, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	target := f.client.Binding()
	target.DaemonExecutable = filepath.Join(filepath.Dir(target.DaemonExecutable), "next-pueued")
	pending := migrationrecord.Record{
		SchemaVersion: task.SchemaVersion, Legacy: migrationrecord.ForBinding(f.client.Binding()), Successor: migrationrecord.ForBinding(target),
		LegacyPID: 123, LegacyProcessStart: "recorded-predecessor", LegacyShutdownRequested: true, LegacyShutdownDispatched: dispatched,
		UpgradeGeneration: migrationrecord.UpgradeGeneration{OperationID: accepted.OperationID, Root: drainread.Subject(pin), Predecessor: f.client.Binding(), Mode: upgradestate.UpgradeOperationRequired, Target: target, LegacyBootID: boot},
	}
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		drain, found, readErr := drainread.Read(pin, accepted.OperationID)
		if readErr != nil || !found {
			return errors.Join(protocol.ErrBinding, readErr)
		}
		authorized := drain
		authorized.Phase = upgradestate.UpgradeAuthorized
		authorized.CompletionAuthorization = drainrecord.OperationRef{OperationID: accepted.OperationID}
		authorized.SelectedPair = drainrecord.Pair{ClientExecutable: target.ClientExecutable, DaemonExecutable: target.DaemonExecutable}
		if writeErr := replacePrivateUpgrade(ctx, pin, drain, authorized, f.client.options); writeErr != nil {
			return writeErr
		}
		if writeErr := publishPrivateMigrationStateContext(ctx, f.base, pending, f.client.options.PrivateGenerationGuard); writeErr != nil {
			return writeErr
		}
		_, linkErr := linkPrivateUpgradeMigration(ctx, pin, authorized, pending, f.client.options)
		return linkErr
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, pending
}

func TestUpgradePredecessorWaitPreservesSourceErrorAtBothShutdownPhases(t *testing.T) {
	for _, dispatched := range []bool{false, true} {
		name := "requested"
		if dispatched {
			name = "dispatched"
		}
		t.Run(name, func(t *testing.T) { testUpgradeWaitSourceForwarding(t, dispatched) })
	}
}

func testUpgradeWaitSourceForwarding(t *testing.T, dispatched bool) {
	t.Helper()
	f, pending := upgradeUnclosedMigrationFixture(t, dispatched)
	for _, cause := range []error{upgradestate.ErrPrivateUpgradePending, errors.Join(upgradestate.ErrPrivateUpgradePending, os.ErrPermission, context.Canceled, os.ErrClosed)} {
		source := &upgradeWaitSourceError{identity: new(int), cause: cause}
		f.client.options.DaemonWaitOwner = upgradeSettlementFixture{err: source}
		f.client.options.processObserver = func(int) (processid.Observation, error) { return processid.Observation{}, nil }
		before := snapshotExecutionTargetTree(t, f.base)
		err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
			var observed migrationrecord.Record
			var waitErr error
			if dispatched {
				observed, waitErr = observeDispatchedPrivateMigrationShutdown(ctx, f.base, f.client.Binding(), pending, f.client.options)
			} else {
				observed, _, waitErr = dispatchPrivateMigrationShutdown(ctx, f.base, f.client, pending)
			}
			if observed != pending || observed.LegacyStopped || observed.UpgradeGeneration.AcceptedStart {
				t.Fatalf("unresolved Wait advanced canonical migration: %+v", observed)
			}
			return waitErr
		})
		forwarded, original := err.(interface{ waitSourceIdentity() *int })
		if !original || forwarded.waitSourceIdentity() != source.identity || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, cause) {
			t.Fatalf("upgrade Wait source error was changed: err=%v", err)
		}
		assertExecutionTargetTreeUnchanged(t, f.base, before)
	}
}
