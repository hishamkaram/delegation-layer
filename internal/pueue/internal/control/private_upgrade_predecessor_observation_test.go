package control

import (
	"context"
	"errors"
	"testing"
)

func TestUpgradePredecessorSubjectRequiresExistingEX(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	expected, found, err := ObservePrivateUpgrade(t.Context(), pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found {
		t.Fatalf("fixture operation unavailable: %v", err)
	}
	before := snapshotPrivateSuccessorTestState(t, f.root)
	diagnostic, err := ReadPrivateUpgradeDiagnosticWithLock(t.Context(), pin, expected)
	if !errors.Is(err, ErrBinding) || diagnostic.Fault != PrivateUpgradeLeaseUnavailable || diagnostic.PredecessorShutdown != nil {
		t.Fatalf("unlocked canonical read succeeded: %+v err=%v", diagnostic, err)
	}
	assertPrivateSuccessorTestStateUnchanged(t, f.root, before)
}

func TestUpgradePredecessorSubjectSharesOrdinaryDiagnostic(t *testing.T) {
	f, pin, pending := upgradeMigrationStorageFixture(t)
	expected, found, err := ObservePrivateUpgrade(t.Context(), pin, pending.UpgradeGeneration.OperationID)
	if err != nil || !found {
		t.Fatalf("fixture operation unavailable: %v", err)
	}
	ordinary, err := ReadPrivateUpgradeDiagnostic(t.Context(), pin, expected)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotPrivateSuccessorTestState(t, f.root)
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
		if !errors.Is(readErr, ErrPrivateUpgradeOperation) || diagnostic.Fault != PrivateUpgradeOperationChanged || diagnostic.PredecessorShutdown != nil {
			t.Fatalf("changed OP became a fact: %+v err=%v", diagnostic, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertPrivateSuccessorTestStateUnchanged(t, f.root, before)
}

func assertUpgradePredecessorSubjectComparison(t *testing.T, subject, again PrivateUpgradePredecessorSubject) {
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
	changed.Diagnostic.Migration = PrivateUpgradeMigrationUnknown
	if subject.Equal(changed) {
		t.Fatal("diagnostic stage was omitted from comparison")
	}
}
