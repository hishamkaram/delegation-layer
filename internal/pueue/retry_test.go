package pueue

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationphase"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// assertRetriedUpgradeIsAcknowledged drives one upgrade transition that finds
// its phase already visible. With the directory barrier failing it must report
// nothing and change nothing; once the barrier holds, the retry reports want.
func assertRetriedUpgradeIsAcknowledged(t *testing.T, operation string, fixture generationGuardFixture, call func(context.Context) (upgradestate.PrivateUpgradeObservation, error), want func(upgradestate.PrivateUpgradeObservation) bool) {
	t.Helper()
	locked := func() (observed upgradestate.PrivateUpgradeObservation, callErr error) {
		lockErr := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
			observed, callErr = call(ctx)
			return nil
		})
		return observed, errors.Join(callErr, lockErr)
	}
	before := fixturefiles.Tree(t, fixture.root)
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	observed, err := locked()
	unblock()
	publicationfixture.AssertUnacknowledged(t, operation, err)
	if observed != (upgradestate.PrivateUpgradeObservation{}) {
		t.Fatalf("%s reported an unacknowledged phase: %+v", operation, observed)
	}
	if !maps.Equal(before, fixturefiles.Tree(t, fixture.root)) {
		t.Fatalf("%s changed the private store on a failed proof", operation)
	}
	if observed, err = locked(); err != nil || !want(observed) {
		t.Fatalf("acknowledged %s = %+v, %v", operation, observed, err)
	}
}

// A phase renamed in before a failed directory barrier is visible to the
// retry. The retry must prove it before reporting the transition done, or a
// crash returns the upgrade to the earlier phase after the caller moved on.
func TestRetriedUpgradeTransitionReportsOnlyAnAcknowledgedPhase(t *testing.T) {
	fixture, pin, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	op := accepted.OperationID
	phase := func(want upgradestate.UpgradePhase) func(upgradestate.PrivateUpgradeObservation) bool {
		return func(observed upgradestate.PrivateUpgradeObservation) bool {
			return observed.OperationID == op && observed.Phase == want && !observed.Completed
		}
	}
	advance := func(ctx context.Context) (upgradestate.PrivateUpgradeObservation, error) {
		return AdvancePrivateUpgradeDrainWithLock(ctx, pin, op, fixture.client.options)
	}
	authorize := func(ctx context.Context) (upgradestate.PrivateUpgradeObservation, error) {
		return AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, fixture.client.options)
	}
	drain, found, err := drainread.Read(pin, op)
	if err != nil || !found {
		t.Fatalf("accepted drain: found=%t err=%v", found, err)
	}
	drain.Phase = upgradestate.UpgradeAwaitingInstallation
	if err = writePrivateUpgrade(fixture.root, drain, true); err != nil {
		t.Fatal(err)
	}
	assertRetriedUpgradeIsAcknowledged(t, "retried drain advance", fixture, advance, phase(upgradestate.UpgradeAwaitingInstallation))
	err = WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		_, authorizeErr := authorize(ctx)
		return authorizeErr
	})
	if err != nil {
		t.Fatal(err)
	}
	assertRetriedUpgradeIsAcknowledged(t, "retried completion authorization", fixture, authorize, phase(upgradestate.UpgradeAuthorized))
	assertRetriedUpgradeIsAcknowledged(t, "advance of an authorized upgrade", fixture, advance, phase(upgradestate.UpgradeAuthorized))
}

// Completion is read from history another call appended. A retry that finds
// it must prove the directory before telling the installer the upgrade is done.
func TestRetriedUpgradeCompletionIsReportedOnlyOnceAcknowledged(t *testing.T) {
	fixture, pin, pending := upgradeMigrationStorageFixture(t)
	completed := pending
	completed.UpgradeGeneration.AcceptedStart = true
	completed.UpgradeGeneration.SuccessorBootID = completed.UpgradeGeneration.LegacyBootID
	completed.UpgradeGeneration.SuccessorPID = 124
	completed.UpgradeGeneration.SuccessorProcessStart = "new-native-start"
	completed.UpgradeGeneration.Completed = true
	op := completed.UpgradeGeneration.OperationID
	options := fixture.client.options
	options.DaemonWaitOwner = &upgradeNativeWaitOwner{}
	complete := func(ctx context.Context) (upgradestate.PrivateUpgradeObservation, error) {
		client, observed, err := CompletePrivateUpgradeWithLock(ctx, pin, op, func(context.Context) (string, string, error) {
			t.Error("recorded completion reselected its target")
			return "", "", protocol.ErrConfiguration
		}, options)
		if client != nil {
			err = errors.Join(err, client.Close())
		}
		return observed, err
	}
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		if err := replacePrivateMigrationRecordContext(ctx, fixture.base, pending, completed, options.PrivateGenerationGuard); err != nil {
			return err
		}
		if err := stageUpgradePublicationInterruption(fixture.root, fixture.base, completed, "migration_removed"); err != nil {
			return err
		}
		_, completeErr := complete(ctx)
		return completeErr
	})
	if err != nil {
		t.Fatal(err)
	}
	done := func(observed upgradestate.PrivateUpgradeObservation) bool {
		return observed.OperationID == op && observed.Completed
	}
	assertRetriedUpgradeIsAcknowledged(t, "retried upgrade completion", fixture, complete, done)
	assertRetriedUpgradeIsAcknowledged(t, "authorization of a completed upgrade", fixture, func(ctx context.Context) (upgradestate.PrivateUpgradeObservation, error) {
		return AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, options)
	}, done)
}

// A replacement is visible from its rename. A barrier that fails after it
// leaves the record published and unproven, which is uncertainty and not only
// a configuration fault; the original cause stays attached.
func TestReplacementWhoseBarrierFailsIsReportedUncertain(t *testing.T) {
	fixture, _ := runtimeRestartJournalFixture(t)
	path := identityrecord.DaemonPath(fixture.base)
	before := fixturefiles.Read(t, path)
	identity := migration.ForBinding(fixture.client.Binding())
	identity.Executable += "-replacement"
	data, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	err = replacePrivateDaemonIdentityRecord(fixture.base, data)
	unblock()
	publicationfixture.AssertUnacknowledged(t, "replacement with a failed barrier", err)
	if after := fixturefiles.Read(t, path); bytes.Equal(after, before) || !bytes.Equal(after, data) {
		t.Fatal("the fault did not leave the replacement visible, so it is not a post-rename barrier fault")
	}
	if err = replacePrivateDaemonIdentityRecord(fixture.base, data); err != nil {
		t.Fatalf("acknowledged replacement retry: %v", err)
	}
}

// Each of these retries finds a record an earlier call renamed in and then
// re-establishes its durability before the caller proceeds. A failed barrier
// there is the same unproven publication and carries the same class.
func TestRetriedPublicationReestablishesDurabilityAsProof(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, generationGuardFixture) func() error{
		"reconciled binding": func(_ *testing.T, fixture generationGuardFixture) func() error {
			binding := fixture.client.Binding()
			return func() error { return replaceReconciledPrivateBinding(fixture.root, binding, binding) }
		},
		"pending bootstrap config": func(t *testing.T, fixture generationGuardFixture) func() error {
			resolution, err := privateResolution(fixture.client.options)
			if err != nil {
				t.Fatal(err)
			}
			if err = markPrivateBootstrapPending(fixture.root); err != nil {
				t.Fatal(err)
			}
			return func() error {
				return validateExistingPrivateConfig(t.Context(), fixture.root, fixture.client.Binding().ConfigPath, fixture.base, resolution, fixture.client.options.PrivateGenerationGuard)
			}
		},
		"prepared callback alias": func(t *testing.T, fixture generationGuardFixture) func() error {
			if err := fixture.client.PersistPrivateRecoveryBinding(fixture.root); err != nil {
				t.Fatal(err)
			}
			return func() error { return syncPreparedPrivateCallback(fixture.root, fixture.base) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newGenerationGuardFixture(t)
			if err := publishPrivateSupervisorBindingIfAbsentContext(t.Context(), fixture.root, fixture.client.Binding(), allowPrivateGenerationForTest{}); err != nil {
				t.Fatal(err)
			}
			retry := prepare(t, fixture)
			unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
			err := retry()
			unblock()
			publicationfixture.AssertUnacknowledged(t, name, err)
			if err = retry(); err != nil {
				t.Fatalf("acknowledged %s retry: %v", name, err)
			}
		})
	}
}

// A repeated restart acceptance returns the recorded acceptance. It is
// returned only with its proof: a failed barrier yields no record to act on.
func TestRepeatedRestartAcceptanceIsReturnedOnlyOnceAcknowledged(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	acceptRuntimeRestartTest(t, fixture, from)
	current, found, err := bootstraprecord.Read(fixture.root)
	if err != nil || !found || current.RuntimeRestart == nil {
		t.Fatalf("recorded acceptance: found=%t err=%v", found, err)
	}
	candidate := *current.RuntimeRestart
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	accepted, err := replaceRuntimeRestartAcceptance(fixture.root, current, candidate)
	unblock()
	publicationfixture.AssertUnacknowledged(t, "repeated restart acceptance", err)
	if accepted.From != "" || accepted.Phase != "" || accepted.Binding != (supervisorref.SupervisorRef{}) {
		t.Fatalf("unacknowledged acceptance was returned: %+v", accepted)
	}
	if accepted, err = replaceRuntimeRestartAcceptance(fixture.root, current, candidate); err != nil || accepted.From != candidate.From || accepted.Phase != candidate.Phase || accepted.Binding != candidate.Binding {
		t.Fatalf("acknowledged acceptance = %+v, %v; want %+v", accepted, err, candidate)
	}
}

// A maintenance transition follows the generation match, so its entry proves
// the records the match was read from. The report entry stays barrier-free.
func TestMaintenanceGenerationMatchIsProvenOnlyForATransition(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	type match func(context.Context, string, supervisorref.SupervisorRef, supervisorref.SupervisorRef) (bool, error)
	leased := func(check match, saved string) (matched bool, checkErr error) {
		lockErr := WithSupervisorLeaseContext(t.Context(), root, func(ctx context.Context) error {
			matched, checkErr = check(ctx, root, bindings[saved], bindings["B"])
			return nil
		})
		return matched, errors.Join(checkErr, lockErr)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, filepath.Join(root, privatepath.SupervisorDirectory))
	matched, err := leased(ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock, "A")
	publicationfixture.AssertUnacknowledged(t, "maintenance generation match", err)
	if matched {
		t.Fatal("an unacknowledged generation permitted a maintenance transition")
	}
	if matched, err = leased(PrivateSupervisorMaintenanceGenerationMatchesWithLock, "A"); err != nil || !matched {
		t.Fatalf("maintenance report = %t, %v; a report needs no barrier", matched, err)
	}
	if matched, err = leased(ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock, "X"); matched || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("unconnected generation = %t, %v; no match grants nothing and needs no barrier", matched, err)
	}
	unblock()
	if matched, err = leased(ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock, "A"); err != nil || !matched {
		t.Fatalf("acknowledged maintenance match = %t, %v", matched, err)
	}
}

// cancelAfterContext reports cancellation from its Nth Err call onward, so a
// test can cancel a lock-held check at each of its cancellation points.
type cancelAfterContext struct {
	context.Context
	remaining *int
}

func (c cancelAfterContext) Err() error {
	if *c.remaining <= 0 {
		return context.Canceled
	}
	*c.remaining--
	return c.Context.Err()
}

// An edge is an authorization. A check that was cancelled, even at its last
// step, returns the cancellation alone and never a granted edge beside it.
func TestCancelledMigrationEdgeCheckGrantsNothing(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	for name, check := range map[string]func(context.Context, string, supervisorref.SupervisorRef, supervisorref.SupervisorRef) (bool, error){
		"published": generationhistory.EdgePublishedWithLock,
		"complete":  generationhistory.EdgeCompleteWithLock,
	} {
		granted, cancelled := false, 0
		for allowed := 0; !granted; allowed++ {
			if allowed > 64 {
				t.Fatalf("%s edge was never granted; the check has more cancellation points than this test walks", name)
			}
			remaining := allowed
			var err error
			lockErr := WithBootstrapLock(t.Context(), root, func() error {
				granted, err = check(cancelAfterContext{Context: t.Context(), remaining: &remaining}, root, bindings["A"], bindings["B"])
				return nil
			})
			if lockErr != nil {
				t.Fatal(lockErr)
			}
			if err != nil && (granted || !errors.Is(err, context.Canceled)) {
				t.Fatalf("%s edge cancelled after %d checks = %t, %v; want no grant beside the cancellation", name, allowed, granted, err)
			}
			if err != nil {
				cancelled++
			}
		}
		if cancelled == 0 {
			t.Fatalf("%s edge was never cancelled, so the case proves nothing", name)
		}
	}
}

// A resolved generation is an answer callers map tasks onto. Cancelled at any
// point, including the last, each resolver returns the cancellation alone.
func TestCancelledSuccessorResolutionReturnsNoGeneration(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	assertCancelledSuccessorResolution(t, root, "connected history", bindings["A"], generationphase.TaskRead)
	assertCancelledSuccessorResolution(t, root, "published generation", bindings["B"], generationphase.TaskRead)
	pin, err := controlpin.Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	err = WithExistingBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		_, beginErr := BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}})
		return beginErr
	})
	if err != nil {
		t.Fatal(err)
	}
	assertCancelledSuccessorResolution(t, root, "draining predecessor history", bindings["A"], generationphase.UpgradeControl)
}

func assertCancelledSuccessorResolution(t *testing.T, root, name string, saved supervisorref.SupervisorRef, purpose generationphase.Purpose) {
	t.Helper()
	found, cancelled := false, 0
	for allowed := 0; !found; allowed++ {
		if allowed > 64 {
			t.Fatalf("%s was never resolved; the resolver has more cancellation points than this test walks", name)
		}
		remaining := allowed
		var mapped supervisorref.SupervisorRef
		var err error
		lockErr := WithBootstrapLock(t.Context(), root, func() error {
			mapped, found, err = generationfacts.Resolve(cancelAfterContext{Context: t.Context(), remaining: &remaining}, root, saved, purpose)
			return nil
		})
		if lockErr != nil {
			t.Fatal(lockErr)
		}
		if err != nil && (found || mapped != (supervisorref.SupervisorRef{}) || !errors.Is(err, context.Canceled)) {
			t.Fatalf("%s cancelled after %d checks = %+v, %t, %v; want no generation beside the cancellation", name, allowed, mapped, found, err)
		}
		if err != nil {
			cancelled++
		}
	}
	if cancelled == 0 {
		t.Fatalf("%s was never cancelled, so the case proves nothing", name)
	}
}
