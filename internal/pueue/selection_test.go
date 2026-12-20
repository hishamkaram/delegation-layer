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
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// publishedPairRecords are the generation records a refused observation or
// deferral must leave byte-identical.
func publishedPairRecords(stateRoot string) []string {
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	return []string{
		identityrecord.BindingPath(stateRoot), identityrecord.DaemonPath(base), bootstraprecord.Path(stateRoot),
		migrationjournal.Path(base), migrationhistory.Path(base),
	}
}

type publishedPairSnapshot map[string][]byte

func snapshotPublishedPairRecords(t *testing.T, stateRoot string) publishedPairSnapshot {
	t.Helper()
	snapshot := publishedPairSnapshot{}
	for _, path := range publishedPairRecords(stateRoot) {
		if data, present := fixturefiles.Snapshot(t, path); present {
			snapshot[path] = data
		}
	}
	return snapshot
}

func (snapshot publishedPairSnapshot) assertUnchanged(t *testing.T, stateRoot string) {
	t.Helper()
	for _, path := range publishedPairRecords(stateRoot) {
		data, present := snapshot[path]
		fixturefiles.AssertUnchanged(t, path, data, present)
	}
	supervisorfixture.AssertStarts(t, stateRoot, 1)
}

func observePublishedTestPair(t *testing.T, stateRoot string) (PublishedPairAvailability, error) {
	t.Helper()
	var availability PublishedPairAvailability
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		var observeErr error
		availability, observeErr = ObservePublishedPrivatePairWithLock(ctx, stateRoot, Options{ObservationTimeout: privateTestObservationTimeout})
		return observeErr
	})
	return availability, err
}

func privateRecoveryReason(err error) string {
	var recovery *recoveryfault.PrivateRecoveryError
	if errors.As(err, &recovery) {
		return recovery.ReasonCode
	}
	return ""
}

// TestObservePublishedPairReportsFactsBeforeMutation observes each clean
// availability fact and each fault of the completed published pair. A launch
// witness for a relocated pair is Incomplete even while the published pair is
// present and healthy, so completeness is decided before presence. Faults
// return no fact. No observation changes a record or starts a daemon.
func TestObservePublishedPairReportsFactsBeforeMutation(t *testing.T) {
	cases := []struct {
		name   string
		inject func(*testing.T, supervisorfixture.Paths, supervisorref.SupervisorRef, supervisorref.SupervisorRef)
		want   PublishedPairAvailability
		reason string
	}{
		{name: "ready", want: PublishedPairReady},
		{name: "relocated launch witness", want: PublishedPairIncomplete, inject: func(t *testing.T, _ supervisorfixture.Paths, original, candidate supervisorref.SupervisorRef) {
			fixturefiles.WriteRecord(t, identityrecord.DaemonPath(filepath.Dir(original.ConfigPath)), migration.ForBinding(candidate))
		}},
		{name: "missing member", want: PublishedPairMemberMissing, inject: func(t *testing.T, _ supervisorfixture.Paths, original, _ supervisorref.SupervisorRef) {
			fixturefiles.Remove(t, original.ClientExecutable)
		}},
		{name: "unreadable launch witness", reason: "state_unreadable", inject: func(t *testing.T, _ supervisorfixture.Paths, original, _ supervisorref.SupervisorRef) {
			writePrivateTestFile(t, identityrecord.DaemonPath(filepath.Dir(original.ConfigPath)), "{")
		}},
		{name: "unreadable migration record", reason: "state_unreadable", inject: func(t *testing.T, _ supervisorfixture.Paths, original, _ supervisorref.SupervisorRef) {
			writePrivateTestFile(t, migrationjournal.Path(filepath.Dir(original.ConfigPath)), "{")
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, original, candidate := newPrivateReconciliationFixture(t)
			if testCase.inject != nil {
				testCase.inject(t, fixture, original, candidate)
			}
			before := snapshotPublishedPairRecords(t, fixture.StateRoot)
			availability, err := observePublishedTestPair(t, fixture.StateRoot)
			if availability != testCase.want {
				t.Fatalf("availability = %d, want %d (err %v)", availability, testCase.want, err)
			}
			if testCase.want != 0 && err != nil {
				t.Fatalf("clean fact %d carried an error: %v", availability, err)
			}
			if testCase.want == 0 && (!errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || privateRecoveryReason(err) != testCase.reason) {
				t.Fatalf("fault = %v (reason %q), want migration-required with reason %q", err, privateRecoveryReason(err), testCase.reason)
			}
			before.assertUnchanged(t, fixture.StateRoot)
		})
	}
	t.Run("not published", func(t *testing.T) {
		fixture := supervisorfixture.New(t)
		rootfixture.Directory(t, filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory))
		if availability, err := observePublishedTestPair(t, fixture.StateRoot); availability != PublishedPairNotPublished || err != nil {
			t.Fatalf("empty root availability = %d, %v", availability, err)
		}
	})
}

func reconcilePublishedTestAttempt(t *testing.T, fixture supervisorfixture.Paths, candidate supervisorref.SupervisorRef) (PublishedPairReconciliation, error) {
	t.Helper()
	var outcome PublishedPairReconciliation
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		var attemptErr error
		outcome, attemptErr = ReconcilePublishedPrivatePairAttemptWithLock(ctx, fixture.StateRoot, func(context.Context) (string, string, error) {
			return candidate.ClientExecutable, candidate.DaemonExecutable, nil
		}, Options{ObservationTimeout: privateTestObservationTimeout})
		return attemptErr
	})
	return outcome, err
}

// TestReconcileAttemptSeparatesCleanDeferralFromReadFault pairs each typed
// reconciliation outcome with the legacy error projection over the same
// state. A readable transition or live endpoint is a clean deferral fact with
// its existing reason; an unreadable record beside a restart intent is a
// state_unreadable error, never transition_pending. Nothing mutates.
func TestReconcileAttemptSeparatesCleanDeferralFromReadFault(t *testing.T) {
	cases := []struct {
		name   string
		inject func(*testing.T, supervisorfixture.Paths, supervisorref.SupervisorRef, supervisorref.SupervisorRef)
		want   PublishedPairReconciliation
		reason string
	}{
		{name: "history references pair", want: PublishedPairTransitionPending, reason: "transition_pending", inject: func(t *testing.T, fixture supervisorfixture.Paths, original, _ supervisorref.SupervisorRef) {
			injectPrivateReconciliationFault(t, fixture, original, migration.ForBinding(original), "history-predecessor")
			fixturefiles.Remove(t, original.ClientExecutable)
		}},
		{name: "restart intent beside readable migration", want: PublishedPairTransitionPending, reason: "transition_pending", inject: func(t *testing.T, fixture supervisorfixture.Paths, original, candidate supervisorref.SupervisorRef) {
			publishTestPairRestartIntent(t, fixture.StateRoot, original, candidate)
			other := migration.ForBinding(original)
			other.Executable += "-other"
			fixturefiles.WriteRecord(t, migrationjournal.Path(filepath.Dir(original.ConfigPath)), migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(original), Successor: other})
		}},
		{name: "live endpoint with missing member", want: PublishedPairLiveUnavailable, reason: "published_pair_unavailable_live", inject: func(t *testing.T, _ supervisorfixture.Paths, original, _ supervisorref.SupervisorRef) {
			fixturefiles.Remove(t, original.ClientExecutable)
		}},
		{name: "restart intent beside unreadable migration", reason: "state_unreadable", inject: func(t *testing.T, fixture supervisorfixture.Paths, original, candidate supervisorref.SupervisorRef) {
			publishTestPairRestartIntent(t, fixture.StateRoot, original, candidate)
			writePrivateTestFile(t, migrationjournal.Path(filepath.Dir(original.ConfigPath)), "{")
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, original, candidate := newPrivateReconciliationFixture(t)
			testCase.inject(t, fixture, original, candidate)
			before := snapshotPublishedPairRecords(t, fixture.StateRoot)
			outcome, err := reconcilePublishedTestAttempt(t, fixture, candidate)
			if outcome != testCase.want || (testCase.want != 0) == (err != nil) {
				t.Fatalf("attempt = %d, %v; want outcome %d", outcome, err, testCase.want)
			}
			if testCase.want == 0 && privateRecoveryReason(err) != testCase.reason {
				t.Fatalf("attempt fault reason = %q, want %q: %v", privateRecoveryReason(err), testCase.reason, err)
			}
			legacy := reconcilePrivateTestPair(t, fixture, candidate)
			if !errors.Is(legacy, protocol.ErrPrivateSupervisorMigrationRequired) || privateRecoveryReason(legacy) != testCase.reason {
				t.Fatalf("legacy projection = %v (reason %q), want reason %q", legacy, privateRecoveryReason(legacy), testCase.reason)
			}
			before.assertUnchanged(t, fixture.StateRoot)
		})
	}
}

func publishTestPairRestartIntent(t *testing.T, stateRoot string, original, candidate supervisorref.SupervisorRef) {
	t.Helper()
	fixturefiles.WriteRecord(t, bootstraprecord.Path(stateRoot), bootstraprecord.Record{
		SchemaVersion: task.SchemaVersion,
		Restart:       &bootstraprecord.PairRestartIntent{Predecessor: original, Target: candidate},
	})
}

func TestRestartAttemptRefusesIncompleteOrStoppedTargetBeforeSelection(t *testing.T) {
	for _, fault := range []string{"missing publication", "missing witness", "stopped target"} {
		t.Run(fault, func(t *testing.T) {
			fixture, original, candidate := newPrivateReconciliationFixture(t)
			publishTestPairRestartIntent(t, fixture.StateRoot, original, candidate)
			switch fault {
			case "missing publication":
				fixturefiles.Remove(t, identityrecord.BindingPath(fixture.StateRoot))
			case "missing witness":
				fixturefiles.Remove(t, identityrecord.DaemonPath(filepath.Dir(original.ConfigPath)))
			case "stopped target":
				fixturefiles.Remove(t, filepath.Join(filepath.Dir(original.ConfigPath), "ready"))
			}
			before := snapshotPublishedPairRecords(t, fixture.StateRoot)
			if availability, err := observePublishedTestPair(t, fixture.StateRoot); err != nil || availability != PublishedPairIncomplete {
				t.Fatalf("pending restart availability = %d, %v; want incomplete", availability, err)
			}
			selected := false
			err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
				outcome, attemptErr := ReconcilePublishedPrivatePairAttemptWithLock(ctx, fixture.StateRoot, func(context.Context) (string, string, error) {
					selected = true
					return "", "", os.ErrPermission
				}, Options{ObservationTimeout: privateTestObservationTimeout})
				return errors.Join(attemptErr, outcome.ProjectedError())
			})
			if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || selected {
				t.Fatalf("incomplete restart = %v, selected=%t; want refusal before selection", err, selected)
			}
			if fault == "stopped target" && privateRecoveryReason(err) != "transition_pending" {
				t.Fatalf("stopped exact target reason = %q, want transition_pending: %v", privateRecoveryReason(err), err)
			}
			before.assertUnchanged(t, fixture.StateRoot)
		})
	}
}

func TestReconciliationPreservesSelectorFaults(t *testing.T) {
	for _, selectionErr := range []error{os.ErrPermission, context.Canceled, ErrCompatiblePairUnavailable} {
		t.Run(selectionErr.Error(), func(t *testing.T) {
			fixture, original, _ := newPrivateReconciliationFixture(t)
			fixturefiles.Remove(t, original.ClientExecutable)
			before := snapshotPublishedPairRecords(t, fixture.StateRoot)
			err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
				outcome, attemptErr := ReconcilePublishedPrivatePairAttemptWithLock(ctx, fixture.StateRoot, func(context.Context) (string, string, error) {
					return "", "", selectionErr
				}, Options{})
				if outcome != 0 {
					t.Errorf("selector fault returned reconciliation outcome %d", outcome)
				}
				return attemptErr
			})
			if !errors.Is(err, selectionErr) {
				t.Fatalf("selector error = %v, want %v", err, selectionErr)
			}
			before.assertUnchanged(t, fixture.StateRoot)
		})
	}
}

func TestRestartPublicationRefusesNewTargetBeforeMatchingReplay(t *testing.T) {
	fixture, original, target := newPrivateReconciliationFixture(t)
	publishTestPairRestartIntent(t, fixture.StateRoot, original, target)
	fixturefiles.WriteRecord(t, identityrecord.PublicationPath(fixture.StateRoot), identityrecord.Publication{
		SchemaVersion: task.SchemaVersion, Binding: target,
	})
	other := target
	other.ClientExecutable += "-other"
	before := snapshotPublishedPairRecords(t, fixture.StateRoot)
	pendingBefore := fixturefiles.Read(t, identityrecord.PublicationPath(fixture.StateRoot))
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(context.Context) error {
		return publishPrivateDaemonIdentity(filepath.Dir(target.ConfigPath), other)
	})
	if !errors.Is(err, protocol.ErrBinding) || privateRecoveryReason(err) != "identity_conflict" {
		t.Fatalf("conflicting new publisher = %v; want identity_conflict", err)
	}
	before.assertUnchanged(t, fixture.StateRoot)
	fixturefiles.AssertUnchanged(t, identityrecord.PublicationPath(fixture.StateRoot), pendingBefore, true)
}

func writePrivateTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSettlePublishedPairReconciliationMasksOutcomeOnCloseFault proves the
// release rule of every attempt client: a close fault discards the outcome,
// and the projected deferral reason stays beside the fault in the error.
func TestSettlePublishedPairReconciliationMasksOutcomeOnCloseFault(t *testing.T) {
	closeErr := errors.New("attempt client close failed")
	for _, outcome := range []PublishedPairReconciliation{PublishedPairReconciled, PublishedPairTransitionPending, PublishedPairLiveUnavailable} {
		if got, err := settlePublishedPairReconciliation(outcome, nil, nil); got != outcome || err != nil {
			t.Fatalf("clean release changed outcome %d: %d, %v", outcome, got, err)
		}
		got, err := settlePublishedPairReconciliation(outcome, nil, closeErr)
		if got != 0 || !errors.Is(err, closeErr) {
			t.Fatalf("close fault kept outcome %d: %d, %v", outcome, got, err)
		}
		if projected := outcome.ProjectedError(); projected != nil && privateRecoveryReason(err) != privateRecoveryReason(projected) {
			t.Fatalf("close fault lost reason %q: %v", privateRecoveryReason(projected), err)
		}
	}
	operational := errors.New("restart failed")
	if got, err := settlePublishedPairReconciliation(0, operational, closeErr); got != 0 || !errors.Is(err, operational) || !errors.Is(err, closeErr) {
		t.Fatalf("operational and close faults = %d, %v", got, err)
	}
}

func TestObservePublishedPairSeparatesUpgradeFenceFromUnreadableState(t *testing.T) {
	for _, test := range []struct {
		name, reason string
		corrupt      bool
	}{
		{name: "readable active upgrade", reason: "transition_pending"},
		{name: "active upgrade and unreadable record", reason: "state_unreadable", corrupt: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, pin, _ := upgradeMigrationStorageFixture(t)
			if test.corrupt {
				writePrivateTestFile(t, migrationjournal.Path(fixture.base), "{")
			}
			before := fixturefiles.Tree(t, pin.Root())
			availability, err := observePublishedTestPair(t, pin.Root())
			if availability != 0 || !errors.Is(err, upgradestate.ErrPrivateUpgradePending) || privateRecoveryReason(err) != test.reason {
				t.Fatalf("availability = %d, reason = %q, err = %v; want refused with %q", availability, privateRecoveryReason(err), err, test.reason)
			}
			fixturefiles.AssertAfterUpgrade(t, pin.Root(), before)
		})
	}
}

// driftPublishedTestConfig retargets the published config endpoint, the only
// change the canonical upgrade makes, and returns the drifted bytes.
func driftPublishedTestConfig(t *testing.T, published supervisorref.SupervisorRef) []byte {
	t.Helper()
	data, err := os.ReadFile(published.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	socket := strings.TrimPrefix(published.Endpoint, "unix:")
	drifted := strings.Replace(string(data), socket, socket+"-upgrade", 1)
	if drifted == string(data) {
		t.Fatalf("published config does not name its endpoint %q", socket)
	}
	writePrivateTestFile(t, published.ConfigPath, drifted)
	return []byte(drifted)
}

func observePublishedTestPairContext(t *testing.T, stateRoot string, derive func(context.Context) (context.Context, context.CancelFunc)) (PublishedPairAvailability, error) {
	t.Helper()
	var availability PublishedPairAvailability
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		observed, cancel := derive(ctx)
		defer cancel()
		var observeErr error
		availability, observeErr = ObservePublishedPrivatePairWithLock(observed, stateRoot, Options{ObservationTimeout: privateTestObservationTimeout})
		return observeErr
	})
	return availability, err
}

// Config-only drift of a complete, present pair is a fact only when the
// canonical config parsed and resolved and both installed executables passed
// metadata validation. Every fault beside the drift returns no fact. No
// observation changes a record or starts a daemon.
func TestObservePublishedPairConfigDriftRequiresCleanProof(t *testing.T) {
	cases := []configDriftCase{
		{name: "clean endpoint drift"},
		{name: "malformed config", causes: []error{protocol.ErrConfiguration}, detail: "YAML syntax", inject: func(t *testing.T, published supervisorref.SupervisorRef, _ []byte) {
			writePrivateTestFile(t, published.ConfigPath, "shared: [")
		}},
		{name: "missing config", causes: []error{protocol.ErrConfiguration, os.ErrNotExist}, detail: "open regular file", inject: func(t *testing.T, published supervisorref.SupervisorRef, _ []byte) {
			fixturefiles.Remove(t, published.ConfigPath)
		}},
		{name: "unreadable config", causes: []error{protocol.ErrConfiguration}, detail: "", inject: func(t *testing.T, published supervisorref.SupervisorRef, _ []byte) {
			fixturefiles.Remove(t, published.ConfigPath)
			rootfixture.Directory(t, published.ConfigPath)
		}},
		{name: "symlinked config", causes: []error{protocol.ErrConfiguration}, detail: "symlink path component", inject: func(t *testing.T, published supervisorref.SupervisorRef, drifted []byte) {
			target := published.ConfigPath + ".target"
			writePrivateTestFile(t, target, string(drifted))
			fixturefiles.Remove(t, published.ConfigPath)
			if err := os.Symlink(target, published.ConfigPath); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "resolve fault", causes: []error{socketpath.ErrTooLong}, detail: "", inject: func(t *testing.T, published supervisorref.SupervisorRef, _ []byte) {
			writePrivateTestFile(t, published.ConfigPath, "shared: {unix_socket_path: '/"+strings.Repeat("s", 107)+"'}")
		}},
		{name: "non-executable client", causes: []error{protocol.ErrBinding, protocol.ErrConfiguration}, detail: "executable must be an executable regular file", inject: func(t *testing.T, published supervisorref.SupervisorRef, _ []byte) {
			if err := os.Chmod(published.ClientExecutable, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "non-executable daemon", causes: []error{protocol.ErrBinding, protocol.ErrConfiguration}, daemonFact: true, inject: func(t *testing.T, published supervisorref.SupervisorRef, _ []byte) {
			if err := os.Chmod(published.DaemonExecutable, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "canceled", cause: context.Canceled, derive: func(ctx context.Context) (context.Context, context.CancelFunc) {
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			return canceled, cancel
		}},
		{name: "deadline", cause: context.DeadlineExceeded, derive: func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithDeadline(ctx, time.Now().Add(-time.Second))
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture, original, _ := newPrivateReconciliationFixture(t)
			drifted := driftPublishedTestConfig(t, original)
			if testCase.inject != nil {
				testCase.inject(t, original, drifted)
			}
			derive := testCase.derive
			if derive == nil {
				derive = func(ctx context.Context) (context.Context, context.CancelFunc) { return ctx, func() {} }
			}
			before := snapshotPublishedPairRecords(t, fixture.StateRoot)
			availability, err := observePublishedTestPairContext(t, fixture.StateRoot, derive)
			testCase.assertObserved(t, availability, err)
			if testCase.daemonFact {
				assertConfigDriftDaemonFact(t, original, err)
			}
			before.assertUnchanged(t, fixture.StateRoot)
		})
	}
}

type configDriftCase struct {
	name   string
	inject func(*testing.T, supervisorref.SupervisorRef, []byte)
	derive func(context.Context) (context.Context, context.CancelFunc)
	// cause is a context fault, returned without the migration projection.
	cause error
	// causes are the canonical reader's own sentinels beside the projection;
	// detail is its wrapping text where a sentinel alone is shared.
	causes     []error
	detail     string
	daemonFact bool
}

func assertConfigDriftDaemonFact(t *testing.T, published supervisorref.SupervisorRef, cause error) {
	t.Helper()
	var fact *controlfact.ControlFactError
	if !errors.As(cause, &fact) || fact.ResourceKind != "supervisor" || fact.ResourceID != "recorded_daemon" || fact.FactKind != "executable" || fact.Name != published.DaemonExecutable || fact.ReasonCode != "installation_unusable" {
		t.Fatalf("non-executable daemon lost its named metadata fact: %v", cause)
	}
	if !errors.Is(fact.Cause, protocol.ErrConfiguration) || !strings.Contains(fact.Cause.Error(), "executable must be an executable regular file") {
		t.Fatal("named daemon fact lost the original executable validation cause")
	}
}

// assertObserved requires a clean drift to be the fact with no error, and a
// fault to be no fact carrying its own cause: the context error, or the
// migration-required projection with the reader's exact underlying causes.
func (c configDriftCase) assertObserved(t *testing.T, availability PublishedPairAvailability, err error) {
	t.Helper()
	clean := c.inject == nil && c.derive == nil
	switch {
	case clean && (availability != PublishedPairConfigChanged || err != nil):
		t.Fatalf("clean config drift = %d, %v; want the drift fact", availability, err)
	case !clean && (availability != 0 || err == nil):
		t.Fatalf("faulted config drift = %d, %v; want no fact and its fault", availability, err)
	case c.cause != nil && !errors.Is(err, c.cause):
		t.Fatalf("context fault = %v, want %v", err, c.cause)
	case !clean && c.cause == nil && !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired):
		t.Fatalf("fault = %v, want migration-required", err)
	}
	c.assertCauses(t, err)
}

func (c configDriftCase) assertCauses(t *testing.T, err error) {
	t.Helper()
	if c.detail != "" && !strings.Contains(err.Error(), c.detail) {
		t.Fatalf("fault = %v, want the reader's %q cause", err, c.detail)
	}
	for _, cause := range c.causes {
		if !errors.Is(err, cause) {
			t.Fatalf("fault = %v lost its underlying cause %v", err, cause)
		}
	}
}

// Strict preparation of the same clean drift keeps its exact refusal.
func TestPreparePublishedPrivateRefusesCleanConfigDrift(t *testing.T) {
	fixture, original, _ := newPrivateReconciliationFixture(t)
	driftPublishedTestConfig(t, original)
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		client, _, prepareErr := PreparePublishedPrivateWithLock(ctx, fixture.StateRoot, Options{ObservationTimeout: privateTestObservationTimeout})
		if client != nil {
			return errors.Join(errors.New("strict preparation accepted a drifted config"), client.Close())
		}
		return prepareErr
	})
	if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("strict preparation of config drift = %v", err)
	}
}

// Close injection is unavailable through observation, so the settlement it
// shares is tested directly: a close fault discards any fact and keeps the
// drift projection beside the fault; a projection-free fact keeps the fault.
func TestSettlePublishedPairAvailabilityKeepsProjectionBesideCloseFault(t *testing.T) {
	closeFault := errors.New("close fault")
	if availability, err := settlePublishedPairAvailability(PublishedPairConfigChanged, closeFault); availability != 0 || !errors.Is(err, closeFault) || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("drift close fault = %d, %v", availability, err)
	}
	if availability, err := settlePublishedPairAvailability(PublishedPairReady, closeFault); availability != 0 || !errors.Is(err, closeFault) || err.Error() != closeFault.Error() {
		t.Fatalf("ready close fault = %d, %v", availability, err)
	}
	if availability, err := settlePublishedPairAvailability(PublishedPairConfigChanged, nil); availability != PublishedPairConfigChanged || err != nil {
		t.Fatalf("clean drift settlement = %d, %v", availability, err)
	}
	if got, want := PublishedPairConfigChanged.ProjectedError(), privatePublishedRecoveryError(protocol.ErrBinding); got == nil || got.Error() != want.Error() || !errors.Is(got, protocol.ErrBinding) {
		t.Fatalf("drift projection = %v, want %v", got, want)
	}
	for _, availability := range []PublishedPairAvailability{PublishedPairReady, PublishedPairNotPublished, PublishedPairIncomplete, PublishedPairMemberMissing} {
		if err := availability.ProjectedError(); err != nil {
			t.Fatalf("fact %d projected %v", availability, err)
		}
	}
}
