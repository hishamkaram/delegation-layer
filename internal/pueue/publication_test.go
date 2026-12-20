package pueue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPublishedPreparationReplayDoesNotAdvertisePremutationRefusal(t *testing.T) {
	fixture, candidate := interruptPrivateRestartPublication(t, "block-daemon-publication")
	pending, found, err := identityrecord.ReadPublication(fixture.StateRoot)
	if err != nil || !found || pending.Binding != candidate {
		t.Fatalf("actual interrupted publication missing: %+v found=%t err=%v", pending, found, err)
	}
	published, found, err := bindingrecord.Read(fixture.StateRoot)
	if err != nil || !found || published != candidate {
		t.Fatalf("interrupted binding publication missing: %+v found=%t err=%v", published, found, err)
	}
	before := fixturefiles.Read(t, bootstraprecord.Path(fixture.StateRoot))
	if err = os.Remove(identityrecord.DaemonPath(filepath.Dir(candidate.ConfigPath))); err != nil {
		t.Fatal(err)
	}
	err = WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		client, prepared, prepareErr := PreparePublishedPrivateWithLock(ctx, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
		if client != nil {
			t.Cleanup(func() {
				if closeErr := client.CloseAfterPending(prepareErr); closeErr != nil {
					t.Error(closeErr)
				}
			})
		}
		if !prepared {
			t.Error("replayed published generation was not reported")
		}
		return prepareErr
	})
	assertPrivatePublicationReplay(t, fixture.StateRoot, candidate, before)
	assertPrivateTransitionPostconditionError(t, err)
	if err = reconcilePrivateTestPair(t, fixture, candidate); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	complete, err := generationhistory.Complete(fixture.StateRoot, candidate)
	if err != nil || !complete {
		t.Fatalf("recovery did not complete the same generation: complete=%t err=%v", complete, err)
	}
}

func assertPrivatePublicationReplay(t *testing.T, stateRoot string, candidate supervisorref.SupervisorRef, bootstrapBefore []byte) {
	t.Helper()
	identity, found, err := identityrecord.ReadDaemon(filepath.Dir(candidate.ConfigPath))
	if err != nil || !found || identity != migration.ForBinding(candidate) {
		t.Fatalf("replay did not publish exact identity: %+v found=%t err=%v", identity, found, err)
	}
	if _, found, err = identityrecord.ReadPublication(stateRoot); err != nil || found {
		t.Fatalf("replayed publication journal remains: found=%t err=%v", found, err)
	}
	if after := fixturefiles.Read(t, bootstraprecord.Path(stateRoot)); !bytes.Equal(bootstrapBefore, after) {
		t.Fatal("preparation changed the exact unfinished restart intent")
	}
	complete, err := generationhistory.Complete(stateRoot, candidate)
	if err != nil || complete {
		t.Fatalf("unfinished restart was accepted as complete: complete=%t err=%v", complete, err)
	}
	supervisorfixture.AssertStarts(t, stateRoot, 2)
}

// A failed alias barrier can arrive while refusing Busy or later, during
// deferred preservation after a queue refusal. Neither permits another
// preservation attempt or a stop in the same migration.
func TestPrivateMigrationPreservationFailureWithholdsRefusal(t *testing.T) {
	for _, refusal := range []error{ErrPrivateSupervisorMigrationBusy, protocol.ErrPrivateSupervisorMigrationRequired} {
		t.Run(refusal.Error(), func(t *testing.T) {
			f := newPreparedPrivateObservationPair(t)
			writePreparedPrivateQueue(t, f, true)
			cause := errors.New("queue policy detail")
			commits := failFirstPrivatePreservation(t, f, errors.Join(refusal, cause))
			err := migratePreparedPrivateWriter(t, f, f.successor)
			publicationfixture.AssertUnacknowledged(t, "preserve previous supervisor", err)
			if errors.Is(err, ErrPrivateSupervisorMigrationBusy) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, cause) || !errors.Is(err, os.ErrPermission) {
				t.Errorf("failed preservation must keep independent causes only: %v", err)
			}
			if got := commits(); got != 1 {
				t.Errorf("made %d preservation attempts after one queue decision", got)
			}
			fixturefiles.AssertUnchanged(t, recoverybinding.RecordPath(f.stateRoot), nil, false)
			assertUnstoppedPrivatePredecessor(t, f, 1)
			f.successor.options.PrivateMigrationAuthorizer = allowPrivateMigrationForTest
			if err = migratePreparedPrivateWriter(t, f, f.successor); !errors.Is(err, ErrPrivateSupervisorMigrationBusy) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("retry lost the live Busy refusal: %v", err)
			}
			assertBusyPreparedPrivateObservation(t, f)
		})
	}
}

func TestPrivateMigrationPreservationFailureDoesNotStopRecoveredBusyQueue(t *testing.T) {
	f := newPreparedPrivateObservationPair(t)
	if err := f.legacy.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.legacy.WaitUnavailable(t.Context()); err != nil {
		t.Fatal(err)
	}
	writePreparedPrivateQueue(t, f, true)
	commits := failFirstPrivatePreservation(t, f, ErrPrivateSupervisorMigrationBusy)
	err := migratePreparedPrivateWriter(t, f, f.successor)
	publicationfixture.AssertUnacknowledged(t, "preserve recovered predecessor", err)
	if errors.Is(err, ErrPrivateSupervisorMigrationBusy) || commits() != 1 {
		t.Fatalf("recovered predecessor: attempts=%d err=%v", commits(), err)
	}
	// This migration started the second daemon. Suppression of Busy must
	// not make it eligible for the recovered-daemon stop path.
	assertUnstoppedPrivatePredecessor(t, f, 2)
}

func failFirstPrivatePreservation(t *testing.T, f preparedPrivateObservationFixture, refusal error) func() int {
	t.Helper()
	authorized, attempts := false, 0
	f.successor.options.PrivateMigrationAuthorizer = func(ctx context.Context, root string, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		if !errors.Is(allowPrivateMigrationForTest(ctx, root, binding, jobs), ErrPrivateSupervisorMigrationBusy) {
			t.Fatal("fixture queue was not busy")
		}
		authorized = true
		return refusal
	}
	f.successor.options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, root string, commit func() error) error {
		if authorized {
			attempts++
			if attempts == 1 {
				unblock := publicationfixture.BlockDirectoryBarrier(t, filepath.Join(root, privatepath.SupervisorDirectory))
				defer unblock()
			}
		}
		return commit()
	})
	return func() int { return attempts }
}

func assertUnstoppedPrivatePredecessor(t *testing.T, f preparedPrivateObservationFixture, starts int) {
	t.Helper()
	record, found, err := migrationjournal.Read(filepath.Join(f.stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found || record != preparedPrivateObservationRecord(f) {
		t.Fatalf("refusal crossed the shutdown boundary: found=%t err=%v", found, err)
	}
	if err = f.legacy.Ready(t.Context()); err != nil {
		t.Fatalf("legacy endpoint unavailable: %v", err)
	}
	assertPreparedPrivatePublishedLegacy(t, f)
	supervisorfixture.AssertStarts(t, f.stateRoot, starts)
}

// Through the whole completion commit, a successor publication whose
// directory barrier fails reports uncertain durability and no migration
// requirement; the retry completes the same commit.
func TestMigrationCompletionKeepsAFailedPublicationProofUncertain(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	record := completedGenerationGuardRecord(fixture)
	if err := publishPrivateMigrationState(fixture.base, record); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	err := fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, record)
	unblock()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("completion over a failed publication proof = %v, want uncertain durability alone", err)
	}
	if err = fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, record); err != nil {
		t.Fatalf("completion after the proof recovered: %v", err)
	}
	assertGenerationCompletionRecords(t, fixture, record)
}

// Clearing the completed journal proves the unlink. A failed barrier leaves
// the removal unproven, which is uncertain durability, not a configuration
// fault alone; the caller's retry acknowledges the directory again.
func TestClearedMigrationJournalIsReportedUncertainUntilAcknowledged(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	record := completedGenerationGuardRecord(fixture)
	if err := publishPrivateMigrationState(fixture.base, record); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	err := clearPrivateMigrationRecord(fixture.base, record)
	unblock()
	publicationfixture.AssertUnacknowledged(t, "cleared migration journal", err)
	if err = recordfile.Acknowledge(fixture.base); err != nil {
		t.Fatalf("acknowledging the cleared journal after the proof recovered: %v", err)
	}
	if _, found, loadErr := migrationjournal.Read(fixture.base); loadErr != nil || found {
		t.Fatalf("cleared journal still present: found=%t err=%v", found, loadErr)
	}
}

// Recovery of a completed generation whose published pair could not be proven
// returns that uncertainty before any fallback classification: an unproven
// pair is neither a changed transition nor an unavailable pair.
func TestUnpreparedPublishedRecoveryReturnsAFailedPairProofFirst(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	proof := fmt.Errorf("%w: published pair proof: injected", prooferr.ErrUncertainDurability)
	recovery, err := recoverUnpreparedPublishedPrivate(t.Context(), unpreparedPublishedPrivate{
		stateRoot: fixture.root, saved: fixture.client.Binding(), published: fixture.client.Binding(), pairErr: proof,
	})
	if recovery.client != nil || recovery.pairUnavailable || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("recovery over an unproven pair = %+v, %v; want uncertain durability alone", recovery, err)
	}
}

// Without a failed proof, an unprepared recovery over a published pair is a
// changed transition, so it is refused as migration-required.
func TestUnpreparedPublishedRecoveryRefusesAChangedTransitionAsMigrationRequired(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	recovery, err := recoverUnpreparedPublishedPrivate(t.Context(), unpreparedPublishedPrivate{
		stateRoot: fixture.root, saved: fixture.client.Binding(), published: fixture.client.Binding(),
	})
	if recovery.client != nil || recovery.pairUnavailable || !prooferr.DecisionIs(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unprepared recovery without a proof failure = %+v, %v; want migration required", recovery, err)
	}
}

// A migration that recovers a missing logical binding derives it from the
// predecessor records it read, so it proves them before the binding becomes
// visible: with the proof failing it reports uncertain durability and
// publishes nothing, and the retry publishes the binding.
func TestRecoveredMigrationBindingIsPublishedOnlyOnProvenRecords(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	binding := client.Binding()
	base := filepath.Dir(binding.ConfigPath)
	fixturefiles.WriteRecord(t, identityrecord.DaemonPath(base), migration.ForBinding(binding))
	if err := os.Remove(identityrecord.BindingPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	migrate := func() error {
		return WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
			if startErr := client.StartPrivate(ctx, fixture.StateRoot); startErr != nil {
				return startErr
			}
			unblock := publicationfixture.BlockDirectoryBarrier(t, base)
			defer unblock()
			return client.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot)
		})
	}
	err := migrate()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("binding recovery over unproven records = %v, want uncertain durability alone", err)
	}
	if _, found, readErr := bindingrecord.Read(fixture.StateRoot); readErr != nil || found {
		t.Fatalf("binding recovery over unproven records published a binding: found=%t err=%v", found, readErr)
	}
	err = WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		return client.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot)
	})
	if published, found, readErr := bindingrecord.Read(fixture.StateRoot); err != nil || readErr != nil || !found || published != binding {
		t.Fatalf("binding recovery after the proof recovered = %v; published=%+v found=%t read=%v", err, published, found, readErr)
	}
}

// A create-once publication that loses to a differing winner it could not
// prove reports only the uncertainty: the unproven winner is not yet a
// binding conflict. Once the proof clears, the retry reports the conflict
// and the winner is unchanged.
func TestPublicationOverAnUnprovenDifferingWinnerIsUncertain(t *testing.T) {
	base := t.TempDir()
	destination := filepath.Join(base, "record.json")
	if err := os.WriteFile(destination, []byte("winner"), 0o600); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	err := recordfile.Publish(base, destination, []byte("loser"))
	unblock()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("publication over an unproven differing winner = %v, want only uncertain durability", err)
	}
	err = recordfile.Publish(base, destination, []byte("loser"))
	if !errors.Is(err, protocol.ErrBinding) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("publication over a proven differing winner = %v, want a binding conflict", err)
	}
	if data, readErr := os.ReadFile(destination); readErr != nil || string(data) != "winner" {
		t.Fatalf("winner changed: %q %v", data, readErr)
	}
}

// An accepted upgrade journal that cannot be read back as written is a binding
// refusal only when its publication was proven: a failed proof keeps its own
// class, so a retry repeats it. Once the proof clears, the refusal is
// unchanged.
func TestUpgradeAcceptanceReadbackKeepsAFailedProofUncertain(t *testing.T) {
	fixture, _ := runtimeRestartJournalFixture(t)
	pin, err := controlpin.Read(t.Context(), fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, found, readErr := bootstraprecord.Read(fixture.root); readErr != nil || found {
		t.Fatalf("fixture already has a bootstrap record: found=%t err=%v", found, readErr)
	}
	facts, err := generationfacts.Load(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	// The journal names a root the pin does not, so it reads back as a
	// different subject than the one written.
	subject := drainread.Subject(pin)
	subject.Inode++
	candidate := drainrecord.Record{Root: subject, Predecessor: facts.Published, OperationID: upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: upgradestate.UpgradeOperationRequired, Phase: upgradestate.UpgradeDraining}
	accept := func(blocked bool) (drainrecord.Record, error) {
		var accepted drainrecord.Record
		lockErr := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
			if blocked {
				unblock := publicationfixture.BlockDirectoryBarrier(t, filepath.Join(fixture.root, privatepath.SupervisorDirectory))
				defer unblock()
			}
			var acceptErr error
			accepted, acceptErr = commitPrivateUpgradeBegin(ctx, pin, candidate, fixture.client.options)
			return acceptErr
		})
		return accepted, lockErr
	}
	accepted, err := accept(true)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrBinding) || accepted != (drainrecord.Record{}) {
		t.Fatalf("unproven acceptance read back differently = %+v, %v; want uncertain durability without a binding refusal", accepted, err)
	}
	if err = os.Remove(bootstraprecord.Path(fixture.root)); err != nil {
		t.Fatal(err)
	}
	accepted, err = accept(false)
	if !errors.Is(err, protocol.ErrBinding) || errors.Is(err, prooferr.ErrUncertainDurability) || accepted != (drainrecord.Record{}) {
		t.Fatalf("proven acceptance read back differently = %+v, %v; want the binding refusal", accepted, err)
	}
}
