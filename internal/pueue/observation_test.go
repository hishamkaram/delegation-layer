package pueue

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestUpgradeAcceptedStartObservationRequiresBootstrapEX(t *testing.T) {
	f, pin, _ := upgradeMigrationStorageFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	before := fixturefiles.Tree(t, f.root)
	observed, stage, err := ObservePrivateUpgradeStartStageWithLock(ctx, pin, "")
	accepted := stage == upgradediagnostic.SuccessorStartAccepted
	if !errors.Is(err, protocol.ErrBinding) || stage != "" || observed != (upgradestate.PrivateUpgradeObservation{}) {
		t.Fatalf("unlocked observation was accepted: observed=%+v accepted=%t err=%v", observed, accepted, err)
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

// These are canonical storage facts, not evidence of native Start or closure.
// In particular, accepted unknown birth must never be reduced to a PID guess.
func TestUpgradeAcceptedStartObservationUsesCanonicalMigration(t *testing.T) {
	for _, test := range []struct {
		name     string
		accepted bool
		birth    bool
	}{
		{name: "before target Start"},
		{name: "accepted unknown birth", accepted: true},
		{name: "accepted recorded birth", accepted: true, birth: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			exerciseUpgradeAcceptedStartObservation(t, test.accepted, test.birth)
		})
	}
}

func exerciseUpgradeAcceptedStartObservation(t *testing.T, wantAccepted, withBirth bool) {
	t.Helper()
	f, pin, pending := upgradeMigrationStorageFixture(t)
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		updated := pending
		updated.UpgradeGeneration.AcceptedStart = wantAccepted
		if withBirth {
			updated.UpgradeGeneration.SuccessorBootID = pending.UpgradeGeneration.LegacyBootID
			updated.UpgradeGeneration.SuccessorPID = 124
			updated.UpgradeGeneration.SuccessorProcessStart = "recorded-successor"
		}
		if updated != pending {
			if err := replacePrivateMigrationRecordContext(ctx, f.base, pending, updated, f.client.options.PrivateGenerationGuard); err != nil {
				return err
			}
		}
		before := fixturefiles.Tree(t, f.root)
		for _, operation := range []upgradestate.UpgradeOperationID{"", pending.UpgradeGeneration.OperationID} {
			observed, stage, err := ObservePrivateUpgradeStartStageWithLock(ctx, pin, operation)
			accepted := stage == upgradediagnostic.SuccessorStartAccepted
			if err != nil || accepted != wantAccepted || observed.OperationID != pending.UpgradeGeneration.OperationID || observed.Completed {
				t.Fatalf("canonical accepted Start changed: observed=%+v accepted=%t want=%t err=%v", observed, accepted, wantAccepted, err)
			}
		}
		fixturefiles.AssertAfterUpgrade(t, f.root, before)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeAcceptedStartObservationFailsClosed(t *testing.T) {
	for _, fault := range []string{"corrupt", "not regular", "missing migrating record", "different operation", "different target"} {
		t.Run(fault, func(t *testing.T) {
			f, pin, pending := upgradeMigrationStorageFixture(t)
			damageUpgradeRefreshFixture(t, migrationjournal.Path(f.base), pending, fault)
			before := fixturefiles.Tree(t, f.root)
			err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
				_, stage, readErr := ObservePrivateUpgradeStartStageWithLock(ctx, pin, "")
				accepted := stage == upgradediagnostic.SuccessorStartAccepted
				if readErr == nil || accepted {
					t.Fatalf("canonical fault became a safe negative fact: accepted=%t err=%v", accepted, readErr)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			fixturefiles.AssertAfterUpgrade(t, f.root, before)
		})
	}
}

func damageUpgradeRefreshFixture(t *testing.T, path string, pending migration.Record, fault string) {
	t.Helper()
	switch fault {
	case "corrupt":
		writeUpgradeRefreshFixture(t, path, []byte("{"))
	case "not regular", "missing migrating record":
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if fault == "not regular" {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	case "different operation", "different target":
		if fault == "different operation" {
			pending.UpgradeGeneration.OperationID = upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("f", 32))
		} else {
			pending.UpgradeGeneration.Target.DaemonExecutable += "-other"
			pending.Successor = migration.ForBinding(pending.UpgradeGeneration.Target)
		}
		data, err := controlrecord.MarshalCanonical(pending)
		if err != nil {
			t.Fatal(err)
		}
		writeUpgradeRefreshFixture(t, path, data)
	}
}

func TestUpgradeAcceptedStartObservationWithoutOperationIsReadOnly(t *testing.T) {
	f, _ := runtimeRestartJournalFixture(t)
	pin, err := controlpin.Read(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, f.root)
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		observed, stage, readErr := ObservePrivateUpgradeStartStageWithLock(ctx, pin, "")
		accepted := stage == upgradediagnostic.SuccessorStartAccepted
		if readErr != nil || stage != "" || observed != (upgradestate.PrivateUpgradeObservation{}) {
			t.Fatalf("ordinary state became an upgrade: observed=%+v accepted=%t err=%v", observed, accepted, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

func TestUpgradeAcceptedStartCompletedReplayDoesNotReadCurrentMigration(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	completed := pending
	completed.UpgradeGeneration.AcceptedStart = true
	completed.UpgradeGeneration.SuccessorBootID = pending.UpgradeGeneration.LegacyBootID
	completed.UpgradeGeneration.SuccessorPID = 124
	completed.UpgradeGeneration.SuccessorProcessStart = "recorded-successor"
	completed.UpgradeGeneration.Completed = true
	if err := appendPrivateMigrationHistory(f.base, completed); err != nil {
		t.Fatal(err)
	}
	bootstrap, found, err := bootstraprecord.Read(f.root)
	if err != nil || !found || bootstrap.DrainV1 == nil {
		t.Fatalf("canonical fixture drain unavailable: found=%t err=%v", found, err)
	}
	current := *bootstrap.DrainV1
	current.OperationID = upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("e", 32))
	current.Phase = upgradestate.UpgradeDraining
	current.CompletionAuthorization = drainrecord.OperationRef{}
	current.SelectedPair = drainrecord.Pair{}
	current.MigrationReference = drainrecord.OperationRef{}
	bootstrap.DrainV1 = &current
	data, err := controlrecord.MarshalCanonical(bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	writeUpgradeRefreshFixture(t, bootstraprecord.Path(f.root), data)
	writeUpgradeRefreshFixture(t, filepath.Join(f.base, "migration.json"), []byte("unreadable current B migration"))
	before := fixturefiles.Tree(t, f.root)
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		observed, stage, readErr := ObservePrivateUpgradeStartStageWithLock(ctx, pin, completed.UpgradeGeneration.OperationID)
		accepted := stage == upgradediagnostic.SuccessorStartAccepted
		if readErr != nil || stage != "" || !observed.Completed || observed.OperationID != completed.UpgradeGeneration.OperationID {
			t.Fatalf("completed A read current B: observed=%+v accepted=%t err=%v", observed, accepted, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

func TestUpgradeAcceptedStartObservationAllowsRecordedCompletionTail(t *testing.T) {
	exerciseUpgradeRefreshCompletedPublication(t, "migration_removed")
}

func TestUpgradeAcceptedStartObservationAllowsRetainedCompletedMigration(t *testing.T) {
	exerciseUpgradeRefreshCompletedPublication(t, "history")
}

func exerciseUpgradeRefreshCompletedPublication(t *testing.T, phase string) {
	t.Helper()
	f, pin, completed := upgradeRefreshCompletedPublicationFixture(t, phase)
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		complete, readErr := migrationhistory.CompletionRecorded(f.root, f.base, completed.UpgradeGeneration.Target, completed)
		if readErr != nil || !complete {
			t.Fatalf("recorded completion fixture lacks exact published completion: complete=%t err=%v", complete, readErr)
		}
		assertUpgradeRefreshRecordedTailReadOnly(t, ctx, pin, completed.UpgradeGeneration.OperationID)
		// Only the existing mutation owner may clear the retained drain. This
		// storage fixture has no installed target and must not select or Start.
		options := f.client.options
		options.DaemonWaitOwner = &upgradeNativeWaitOwner{}
		client, observed, completeErr := CompletePrivateUpgradeWithLock(ctx, pin, completed.UpgradeGeneration.OperationID, func(context.Context) (string, string, error) {
			t.Error("recorded completion tail reselected a target")
			return "", "", protocol.ErrConfiguration
		}, options)
		if client != nil {
			completeErr = errors.Join(completeErr, client.CloseAfterPending(completeErr))
		}
		if completeErr != nil || client != nil || !observed.Completed || observed.OperationID != completed.UpgradeGeneration.OperationID {
			t.Errorf("existing completion owner did not finish the exact tail: observed=%+v client=%t err=%v", observed, client != nil, completeErr)
		}
		return completeErr
	})
	if err != nil {
		t.Fatal(err)
	}
	assertUpgradePublicationWinner(t, f, pin, completed)
}

func assertUpgradeRefreshRecordedTailReadOnly(t *testing.T, ctx context.Context, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID) {
	t.Helper()
	before := fixturefiles.Tree(t, pin.Root())
	for _, selected := range []upgradestate.UpgradeOperationID{"", operation} {
		observed, stage, readErr := ObservePrivateUpgradeStartStageWithLock(ctx, pin, selected)
		// The tail is a validated Start, not an unfinished one: refresh policy
		// must be able to tell it apart to keep the Wait-holding owner.
		if readErr != nil || stage != upgradediagnostic.CompletionRecorded || observed.Completed || observed.Phase != upgradestate.UpgradeMigrating || observed.OperationID != operation {
			t.Errorf("valid completion tail blocked canonical cleanup or synthesized completion: operation=%q observed=%+v stage=%q err=%v", selected, observed, stage, readErr)
		}
	}
	fixturefiles.AssertAfterUpgrade(t, pin.Root(), before)
}

func upgradeRefreshRecordedCompletionFixture(t *testing.T) (generationGuardFixture, taskdir.RootPin, migration.Record) {
	t.Helper()
	return upgradeRefreshCompletedPublicationFixture(t, "migration_removed")
}

// These are the production commit's history-written/drain-held interruption
// points. Process births remain fixture data, not native proof.
func upgradeRefreshCompletedPublicationFixture(t *testing.T, phase string) (generationGuardFixture, taskdir.RootPin, migration.Record) {
	t.Helper()
	f, pin, pending := upgradeMigrationStorageFixture(t)
	completed := pending
	completed.UpgradeGeneration.AcceptedStart = true
	completed.UpgradeGeneration.SuccessorBootID = pending.UpgradeGeneration.LegacyBootID
	completed.UpgradeGeneration.SuccessorPID = 124
	completed.UpgradeGeneration.SuccessorProcessStart = "recorded-successor"
	completed.UpgradeGeneration.Completed = true
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		if err := replacePrivateMigrationRecordContext(ctx, f.base, pending, completed, f.client.options.PrivateGenerationGuard); err != nil {
			return err
		}
		return stageUpgradePublicationInterruption(f.root, f.base, completed, phase)
	})
	if err != nil {
		t.Fatal(err)
	}
	current, found, err := migrationjournal.Read(f.base)
	if err != nil || found != (phase == "history") || found && current != completed {
		t.Fatalf("completed publication fixture has wrong retained migration: found=%t err=%v", found, err)
	}
	return f, pin, completed
}

func TestUpgradeAcceptedStartRetainedCompletionRejectsIncompleteEvidence(t *testing.T) {
	for _, fault := range []string{"missing history", "different history", "corrupt history", "binding", "daemon", "pending publication"} {
		t.Run(fault, func(t *testing.T) {
			f, pin, completed := upgradeRefreshCompletedPublicationFixture(t, "history")
			damageUpgradeRefreshRetainedCompletion(t, f, completed, fault)
			complete, err := migrationhistory.CompletionRecorded(f.root, f.base, completed.UpgradeGeneration.Target, completed)
			if complete || fault == "corrupt history" && err == nil || fault != "corrupt history" && err != nil {
				t.Fatalf("retained completion fixture has wrong missing-evidence cell: complete=%t err=%v", complete, err)
			}
			assertUpgradeRefreshRecordedTailFault(t, pin, completed.UpgradeGeneration.OperationID)
		})
	}
}

func damageUpgradeRefreshRetainedCompletion(t *testing.T, f generationGuardFixture, completed migration.Record, fault string) {
	t.Helper()
	switch fault {
	case "missing history":
		if err := os.Remove(migrationhistory.Path(f.base)); err != nil {
			t.Fatal(err)
		}
	case "different history":
		// Keep the same OP and target but require the exact completed migration,
		// including its accepted successor birth, to match durable history.
		different := completed
		different.UpgradeGeneration.SuccessorPID++
		fixturefiles.WriteRecord(t, migrationhistory.Path(f.base), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{different}})
	case "corrupt history":
		writeUpgradeRefreshFixture(t, migrationhistory.Path(f.base), []byte("{"))
	case "binding":
		fixturefiles.WriteRecord(t, identityrecord.BindingPath(f.root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: completed.UpgradeGeneration.Predecessor})
	case "daemon":
		fixturefiles.WriteRecord(t, identityrecord.DaemonPath(f.base), migration.ForBinding(completed.UpgradeGeneration.Predecessor))
	case "pending publication":
		fixturefiles.WriteRecord(t, identityrecord.PublicationPath(f.root), identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: completed.UpgradeGeneration.Target})
	}
}

func TestUpgradeAcceptedStartRecordedTailRejectsBrokenCorrelation(t *testing.T) {
	for _, field := range []string{"operation", "root", "predecessor", "mode", "target"} {
		t.Run(field, func(t *testing.T) {
			f, pin, completed := upgradeRefreshRecordedCompletionFixture(t)
			corrupt := changeUpgradeRefreshCompletion(completed, field)
			fixturefiles.WriteRecord(t, migrationhistory.Path(f.base), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{corrupt}})
			if field == "target" {
				// Keep the published target internally consistent with history:
				// the missing protection must be linkage to the retained Drain.
				fixturefiles.WriteRecord(t, identityrecord.BindingPath(f.root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: corrupt.UpgradeGeneration.Target})
				fixturefiles.WriteRecord(t, identityrecord.DaemonPath(f.base), migration.ForBinding(corrupt.UpgradeGeneration.Target))
			}
			complete, err := migrationhistory.CompletionRecorded(f.root, f.base, corrupt.UpgradeGeneration.Target, corrupt)
			if err != nil || !complete {
				t.Fatalf("correlation fixture was not otherwise a published completion: complete=%t err=%v", complete, err)
			}
			assertUpgradeRefreshRecordedTailFault(t, pin, completed.UpgradeGeneration.OperationID)
		})
	}
}

func changeUpgradeRefreshCompletion(record migration.Record, field string) migration.Record {
	switch field {
	case "operation":
		record.UpgradeGeneration.OperationID = upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("d", 32))
	case "root":
		record.UpgradeGeneration.Root.ID = strings.Repeat("d", 32)
	case "predecessor":
		record.UpgradeGeneration.Predecessor.ClientExecutable += "-other"
	case "mode":
		record.UpgradeGeneration.Mode = upgradestate.UpgradeReactive
	case "target":
		record.UpgradeGeneration.Target.DaemonExecutable += "-other"
		record.Successor = migration.ForBinding(record.UpgradeGeneration.Target)
	}
	return record
}

func TestUpgradeAcceptedStartRecordedTailRejectsIncompletePublication(t *testing.T) {
	for _, fault := range []string{"binding", "daemon", "pending publication"} {
		t.Run(fault, func(t *testing.T) {
			f, pin, completed := upgradeRefreshRecordedCompletionFixture(t)
			switch fault {
			case "binding":
				fixturefiles.WriteRecord(t, identityrecord.BindingPath(f.root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: completed.UpgradeGeneration.Predecessor})
			case "daemon":
				fixturefiles.WriteRecord(t, identityrecord.DaemonPath(f.base), migration.ForBinding(completed.UpgradeGeneration.Predecessor))
			case "pending publication":
				fixturefiles.WriteRecord(t, identityrecord.PublicationPath(f.root), identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: completed.UpgradeGeneration.Target})
			}
			complete, err := migrationhistory.CompletionRecorded(f.root, f.base, completed.UpgradeGeneration.Target, completed)
			if err != nil || complete {
				t.Fatalf("publication fixture did not provide the false,nil completion cell: complete=%t err=%v", complete, err)
			}
			assertUpgradeRefreshRecordedTailFault(t, pin, completed.UpgradeGeneration.OperationID)
		})
	}
}

func TestUpgradeAcceptedStartRecordedTailRejectsUnreadableHistory(t *testing.T) {
	for _, fault := range []string{"corrupt", "not regular"} {
		t.Run(fault, func(t *testing.T) {
			f, pin, completed := upgradeRefreshRecordedCompletionFixture(t)
			path := migrationhistory.Path(f.base)
			if fault == "corrupt" {
				writeUpgradeRefreshFixture(t, path, []byte("{"))
			} else {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			assertUpgradeRefreshRecordedTailFault(t, pin, completed.UpgradeGeneration.OperationID)
		})
	}
}

func assertUpgradeRefreshRecordedTailFault(t *testing.T, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID) {
	t.Helper()
	before := fixturefiles.Tree(t, pin.Root())
	err := WithExistingBootstrapLockContext(t.Context(), pin.Root(), func(ctx context.Context) error {
		for _, selected := range []upgradestate.UpgradeOperationID{"", operation} {
			observed, stage, readErr := ObservePrivateUpgradeStartStageWithLock(ctx, pin, selected)
			accepted := stage == upgradediagnostic.SuccessorStartAccepted
			if readErr == nil || accepted || observed.Completed || observed.OperationID != operation {
				t.Errorf("invalid completion tail was not rejected with exact pending operation: observed=%+v accepted=%t err=%v", observed, accepted, readErr)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertAfterUpgrade(t, pin.Root(), before)
}

func writeUpgradeRefreshFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRetainedUpgradeDiagnosticUsesExactCanonicalFacts(t *testing.T) {
	for _, test := range []struct {
		name      string
		accepted  bool
		wantStage upgradediagnostic.MigrationStage
		wantBirth string
	}{
		{name: "prepared", wantStage: upgradediagnostic.TargetPrepared, wantBirth: "none"},
		{name: "successor Start accepted with unknown birth", accepted: true, wantStage: upgradediagnostic.SuccessorStartAccepted, wantBirth: "accepted"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, pin, pending := upgradeMigrationStorageFixture(t)
			if test.accepted {
				err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
					updated := pending
					updated.UpgradeGeneration.AcceptedStart = true
					return replacePrivateMigrationRecordContext(ctx, f.base, pending, updated, f.client.options.PrivateGenerationGuard)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			pair := "recorded_missing"
			if !test.accepted {
				// This fixture file is metadata only. The diagnostic must not execute it.
				if err := os.WriteFile(pending.UpgradeGeneration.Target.DaemonExecutable, []byte("not an executable program"), 0o700); err != nil {
					t.Fatal(err)
				}
				pair = "recorded_present"
			}
			facts, err := readTestUpgradeDiagnostic(t, pin, pending.UpgradeGeneration.OperationID)
			if err != nil || facts.Migration != test.wantStage || facts.Target != "validated" ||
				string(facts.SelectedPair) != pair || string(facts.SuccessorStart) != test.wantBirth || facts.Fault != "" {
				t.Fatalf("unexpected validated migration facts: %+v, %v", facts, err)
			}
		})
	}
}

func TestRetainedUpgradeDiagnosticWithNoMigrationRecord(t *testing.T) {
	f, pin, initial := upgradeJournalFixture(t, upgradestate.UpgradeReactive)
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		drain, found, readErr := drainread.Read(pin, initial.OperationID)
		if readErr != nil || !found {
			return errors.Join(protocol.ErrBinding, readErr)
		}
		authorized := drain
		authorized.Phase = upgradestate.UpgradeAuthorized
		return replacePrivateUpgrade(ctx, pin, drain, authorized, f.client.options)
	})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := readTestUpgradeDiagnostic(t, pin, initial.OperationID)
	if err != nil || facts.PredecessorShutdown != nil || facts.Migration != upgradediagnostic.MigrationAbsent || facts.Target != "absent" ||
		facts.SelectedPair != "unselected" || facts.PredecessorStart != "none" || facts.SuccessorStart != "none" || facts.Fault != "" {
		t.Fatalf("unexpected absent migration facts: %+v, %v", facts, err)
	}
}

func TestRetainedUpgradeDiagnosticWithRecordedCompletion(t *testing.T) {
	_, pin, completed := upgradeRefreshCompletedPublicationFixture(t, "migration_removed")
	operation := completed.UpgradeGeneration.OperationID
	facts, err := readTestUpgradeDiagnostic(t, pin, operation)
	if err != nil || facts.PredecessorShutdown != nil || facts.Migration != upgradediagnostic.CompletionRecorded || facts.Target != "validated" ||
		facts.SelectedPair != "recorded_missing" || facts.SuccessorStart != "birth_recorded" || facts.Fault != "" {
		t.Fatalf("retained completion history was lost: %+v, %v", facts, err)
	}
}

func TestRetainedUpgradeDiagnosticRefusesChangedAndInvalidFacts(t *testing.T) {
	for _, test := range []struct {
		damage string
		fault  upgradediagnostic.Fault
	}{
		{damage: "corrupt", fault: upgradediagnostic.MigrationUnreadable},
		{damage: "different target", fault: upgradediagnostic.TargetUnverified},
		{damage: "different operation", fault: upgradediagnostic.TargetUnverified},
		{damage: "missing migrating record", fault: upgradediagnostic.CompletionUnverified},
	} {
		t.Run(test.damage, func(t *testing.T) {
			f, pin, pending := upgradeMigrationStorageFixture(t)
			damageUpgradeRefreshFixture(t, migrationjournal.Path(f.base), pending, test.damage)
			facts, err := readTestUpgradeDiagnostic(t, pin, pending.UpgradeGeneration.OperationID)
			if err == nil || facts.PredecessorShutdown != nil || facts.Fault != test.fault || facts.Migration != upgradediagnostic.MigrationUnknown || facts.Target != "unknown" {
				t.Fatalf("unverified migration became a fact: %+v, %v", facts, err)
			}
		})
	}
	t.Run("changed operation", func(t *testing.T) {
		_, pin, pending := upgradeMigrationStorageFixture(t)
		observed, found, err := upgradeview.Observe(t.Context(), pin, pending.UpgradeGeneration.OperationID)
		if err != nil || !found {
			t.Fatalf("could not select operation: found=%t err=%v", found, err)
		}
		observed.OperationID = upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("e", 32))
		before := fixturefiles.Tree(t, pin.Root())
		facts, err := ReadPrivateUpgradeDiagnostic(t.Context(), pin, observed)
		if !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) || facts.Fault != upgradediagnostic.OperationChanged || facts.Migration != upgradediagnostic.MigrationUnknown {
			t.Fatalf("different operation became a fact: %+v, %v", facts, err)
		}
		fixturefiles.AssertAfterUpgrade(t, pin.Root(), before)
	})
}

func readTestUpgradeDiagnostic(t *testing.T, pin taskdir.RootPin, operation upgradestate.UpgradeOperationID) (upgradediagnostic.Diagnostic, error) {
	t.Helper()
	observed, found, err := upgradeview.Observe(t.Context(), pin, operation)
	if err != nil || !found {
		t.Fatalf("could not select operation: found=%t err=%v", found, err)
	}
	before := fixturefiles.Tree(t, pin.Root())
	facts, err := ReadPrivateUpgradeDiagnostic(t.Context(), pin, observed)
	fixturefiles.AssertAfterUpgrade(t, pin.Root(), before)
	return facts, err
}

// Expected receipts come from the durable contract, independently of the
// projection. No fixture executable is launched by this read.
func TestRetainedUpgradeDiagnosticPredecessorShutdownReceipts(t *testing.T) {
	for _, test := range []struct {
		name     string
		want     upgradediagnostic.PredecessorShutdown
		accepted bool
	}{
		{name: "all false"},
		{name: "requested only", want: upgradediagnostic.PredecessorShutdown{Requested: true}},
		{name: "dispatched unacknowledged", want: upgradediagnostic.PredecessorShutdown{Requested: true, Dispatched: true}},
		{name: "acknowledged not stopped", want: upgradediagnostic.PredecessorShutdown{Requested: true, Dispatched: true, Acknowledged: true}},
		{name: "stopped without dispatch", want: upgradediagnostic.PredecessorShutdown{Requested: true, Stopped: true}},
		{name: "accepted Start", want: upgradediagnostic.PredecessorShutdown{Requested: true, Dispatched: true, Acknowledged: true, Stopped: true}, accepted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, pin, pending := upgradeMigrationStorageFixture(t)
			updated := pending
			updated.LegacyShutdownRequested = test.want.Requested
			updated.LegacyShutdownDispatched = test.want.Dispatched
			updated.LegacyShutdownAcknowledged = test.want.Acknowledged
			updated.LegacyStopped = test.want.Stopped
			updated.UpgradeGeneration.AcceptedStart = test.accepted
			// Establish each earlier journal snapshot as fixture DATA. The
			// transition owner correctly forbids regressing the stopped fixture.
			fixturefiles.WriteRecord(t, migrationjournal.Path(f.base), updated)
			facts, err := readTestUpgradeDiagnostic(t, pin, pending.UpgradeGeneration.OperationID)
			wantStage := "target_prepared"
			if test.accepted {
				wantStage = "successor_start_accepted"
			}
			if err != nil || facts.Fault != "" || string(facts.Migration) != wantStage || facts.PredecessorShutdown == nil || *facts.PredecessorShutdown != test.want {
				t.Fatalf("journal receipts changed: facts=%+v shutdown=%+v want=%+v err=%v", facts, facts.PredecessorShutdown, test.want, err)
			}
			assertUpgradeDiagnosticShutdownJSON(t, facts, test.want)
		})
	}
}

func TestRetainedUpgradeDiagnosticOmitsRetainedCompletionShutdown(t *testing.T) {
	_, pin, completed := upgradeRefreshCompletedPublicationFixture(t, "history")
	facts, err := readTestUpgradeDiagnostic(t, pin, completed.UpgradeGeneration.OperationID)
	if err != nil || facts.Migration != upgradediagnostic.CompletionRecorded || facts.PredecessorShutdown != nil {
		t.Fatalf("completion published pending shutdown receipts: %+v err=%v", facts, err)
	}
}

func TestRetainedUpgradeDiagnosticCanceledWhileBootstrapOwned(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	observed, found, err := upgradeview.Observe(t.Context(), pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found {
		t.Fatalf("operation unavailable: found=%t err=%v", found, err)
	}
	before := fixturefiles.Tree(t, f.root)
	lockPath := filepath.Join(f.base, "bootstrap.lock")
	lockBefore, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	holdUpgradeDiagnosticBootstrapLock(t, f.root)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	waiting := make(chan struct{})
	contended := &upgradeDiagnosticLockWaitContext{Context: ctx, waiting: waiting}
	readDone := make(chan struct{})
	var facts upgradediagnostic.Diagnostic
	var readErr error
	go func() {
		facts, readErr = ReadPrivateUpgradeDiagnostic(contended, pin, observed)
		close(readDone)
	}()
	t.Cleanup(func() { cancel(); <-readDone })
	select {
	case <-waiting:
		// Done is first consulted at the native lock's EWOULDBLOCK wait.
	case <-readDone:
		t.Fatalf("read did not reach contended lock wait: %+v err=%v", facts, readErr)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	<-readDone
	if !errors.Is(readErr, context.Canceled) || facts.Fault != upgradediagnostic.LeaseUnavailable || facts.Migration != upgradediagnostic.MigrationUnknown || facts.PredecessorShutdown != nil {
		t.Fatalf("contended canceled read published receipts: %+v err=%v", facts, readErr)
	}
	lockAfter, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(lockBefore, lockAfter) {
		t.Fatal("diagnostic replaced bootstrap lock")
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

func TestRetainedUpgradeDiagnosticFaultOmitsValidatedShutdown(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	// The selected target path exists but cannot be a valid executable file.
	if err := os.Mkdir(pending.UpgradeGeneration.Target.DaemonExecutable, 0o700); err != nil {
		t.Fatal(err)
	}
	facts, err := readTestUpgradeDiagnostic(t, pin, pending.UpgradeGeneration.OperationID)
	if err == nil || facts.Fault != upgradediagnostic.PairUnverified || facts.PredecessorShutdown != nil {
		t.Fatalf("pair fault published shutdown receipts: %+v err=%v", facts, err)
	}
	lockPath := filepath.Join(f.base, "bootstrap.lock")
	if removeErr := os.Remove(lockPath); removeErr != nil {
		t.Fatal(removeErr)
	}
	observed, found, err := upgradeview.Observe(t.Context(), pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found {
		t.Fatalf("operation unavailable: found=%t err=%v", found, err)
	}
	// Snapshot after the intentional fixture damage, before the observation.
	before := fixturefiles.Tree(t, f.root)
	facts, err = ReadPrivateUpgradeDiagnostic(t.Context(), pin, observed)
	if !errors.Is(err, ErrPrivateSupervisorNotInitialized) || facts.Fault != upgradediagnostic.LeaseUnavailable || facts.PredecessorShutdown != nil {
		t.Fatalf("missing lease published receipts: %+v err=%v", facts, err)
	}
	if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("diagnostic created lock: %v", err)
	}
	fixturefiles.AssertAfterUpgrade(t, f.root, before)
}

// The production lock first consults Done after Flock reports contention.
// This context exposes that existing boundary without changing lock behavior.
type upgradeDiagnosticLockWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *upgradeDiagnosticLockWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

func assertUpgradeDiagnosticShutdownJSON(t *testing.T, facts upgradediagnostic.Diagnostic, want upgradediagnostic.PredecessorShutdown) {
	t.Helper()
	data, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		PredecessorShutdown map[string]bool `json:"predecessor_shutdown"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.PredecessorShutdown) != 4 {
		t.Fatalf("false receipts omitted from JSON: %s", data)
	}
	for field, expected := range map[string]bool{"requested": want.Requested, "dispatched": want.Dispatched, "acknowledged": want.Acknowledged, "stopped": want.Stopped} {
		got, present := wire.PredecessorShutdown[field]
		if !present || got != expected {
			t.Fatalf("wire receipt %s=%t present=%t want=%t", field, got, present, expected)
		}
	}
}

func holdUpgradeDiagnosticBootstrapLock(t *testing.T, root string) {
	t.Helper()
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- WithExistingBootstrapLockContext(t.Context(), root, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	t.Cleanup(func() {
		close(release)
		if ownerErr := <-done; ownerErr != nil {
			t.Errorf("bootstrap owner cleanup: %v", ownerErr)
		}
	})
	select {
	case <-held:
	case ownerErr := <-done:
		// Return the result for cleanup to join without blocking.
		done <- ownerErr
		t.Fatalf("bootstrap owner failed: %v", ownerErr)
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}
