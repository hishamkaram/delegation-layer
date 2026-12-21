package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type generationGuardFunc func(context.Context, string, func() error) error

func (guard generationGuardFunc) GuardPrivateGenerationCommit(ctx context.Context, root string, commit func() error) error {
	return guard(ctx, root, commit)
}

type generationGuardFixture struct {
	root   string
	base   string
	client *Client
	record migration.Record
}

// This fixture binds executable/config identities only. It starts no daemon;
// every short fixture control command is joined by the client on cleanup.
func newGenerationGuardFixture(t *testing.T) generationGuardFixture {
	t.Helper()
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}
	resolution, err := privateResolution(options)
	if err != nil {
		t.Fatal(err)
	}
	config, base, err := ensurePrivateConfigContext(t.Context(), fixture.StateRoot, resolution, options.PrivateGenerationGuard, "")
	if err != nil {
		t.Fatal(err)
	}
	client, err := Bind(t.Context(), fixture.ClientPath, config, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := attachPrivateDaemon(client, fixture.DaemonPath); err != nil {
		t.Fatal(err)
	}
	legacy := migration.ForBinding(client.Binding())
	successor := legacy
	successor.Executable = filepath.Join(filepath.Dir(fixture.DaemonPath), "successor-pueued")
	return generationGuardFixture{
		root: fixture.StateRoot, base: base, client: client,
		record: migration.Record{SchemaVersion: task.SchemaVersion, Legacy: legacy, Successor: successor},
	}
}

func TestPrivateGenerationGuardDeniesPublicationTransactions(t *testing.T) {
	for _, name := range []string{"identity", "binding", "binding-replacement", "migration-create", "migration-replacement", "migration-completion", "recovery-alias"} {
		t.Run(name, func(t *testing.T) {
			fixture := newGenerationGuardFixture(t)
			operation := generationGuardOperation(t, fixture, name)
			before := fixturefiles.Tree(t, fixture.root)
			denied := errors.New("resident generation revoked")
			calls := 0
			guard := generationGuardFunc(func(ctx context.Context, root string, _ func() error) error {
				calls++
				if ctx != t.Context() || root != fixture.root {
					t.Errorf("guard received a different operation context/root")
				}
				return denied
			})
			if err := operation(guard); !errors.Is(err, denied) || calls != 1 {
				t.Fatalf("publication did not honor denied resident grant: calls=%d err=%v", calls, err)
			}
			if after := fixturefiles.Tree(t, fixture.root); !reflect.DeepEqual(before, after) {
				t.Fatal("denied publication changed durable generation state")
			}
			if err := operation(nil); !errors.Is(err, ErrInfrastructureOwnerRequired) {
				t.Fatalf("nil resident grant authorized a new publication: %v", err)
			}
			if after := fixturefiles.Tree(t, fixture.root); !reflect.DeepEqual(before, after) {
				t.Fatal("nil-grant publication changed durable generation state")
			}
		})
	}
}

func generationGuardOperation(t *testing.T, fixture generationGuardFixture, name string) func(PrivateGenerationGuard) error {
	t.Helper()
	binding := fixture.client.Binding()
	switch name {
	case "identity":
		return func(guard PrivateGenerationGuard) error {
			return publishPrivateDaemonIdentityContext(t.Context(), fixture.base, binding, guard)
		}
	case "binding":
		return func(guard PrivateGenerationGuard) error {
			return publishPrivateSupervisorBindingIfAbsentContext(t.Context(), fixture.root, binding, guard)
		}
	case "binding-replacement":
		return func(guard PrivateGenerationGuard) error {
			return replaceReconciledPrivateBindingContext(t.Context(), fixture.root, binding, binding, guard)
		}
	case "migration-create":
		return func(guard PrivateGenerationGuard) error {
			return publishPrivateMigrationStateContext(t.Context(), fixture.base, fixture.record, guard)
		}
	case "migration-replacement":
		if err := publishPrivateMigrationState(fixture.base, fixture.record); err != nil {
			t.Fatal(err)
		}
		replacement := fixture.record
		replacement.Successor.Executable += "-replacement"
		return func(guard PrivateGenerationGuard) error {
			return replacePrivateMigrationRecordContext(t.Context(), fixture.base, fixture.record, replacement, guard)
		}
	case "migration-completion":
		return func(guard PrivateGenerationGuard) error {
			fixture.client.options.PrivateGenerationGuard = guard
			return fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, completedGenerationGuardRecord(fixture))
		}
	case "recovery-alias":
		return func(guard PrivateGenerationGuard) error {
			fixture.client.options.PrivateGenerationGuard = guard
			return fixture.client.PersistPrivateRecoveryBindingContext(t.Context(), fixture.root)
		}
	default:
		t.Fatalf("unknown publication case %q", name)
		return nil
	}
}

func TestPrivateGenerationGuardConfigAndPrepareRefuseColdPublication(t *testing.T) {
	for _, prepare := range []bool{false, true} {
		fixture := supervisorfixture.New(t)
		options := Options{}
		resolution, err := privateResolution(options)
		if err != nil {
			t.Fatal(err)
		}
		if prepare {
			_, err = PreparePrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
		} else {
			_, _, err = ensurePrivateConfigContext(t.Context(), fixture.StateRoot, resolution, nil)
		}
		if !errors.Is(err, ErrInfrastructureOwnerRequired) {
			t.Fatalf("cold config bypassed resident grant: %v", err)
		}
		for _, path := range []string{supervisorroot.ConfigPath(fixture.StateRoot), bootstraprecord.Path(fixture.StateRoot)} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unowned cold config published %s: %v", filepath.Base(path), err)
			}
		}
	}
}

func TestPrivateGenerationGuardRepairAuthorizationRunsInsideCommit(t *testing.T) {
	root, resolution := socketfixture.CompactDarwinRoot(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		t.Fatal(err)
	}
	if err := markPrivateBootstrapPending(root); err != nil {
		t.Fatal(err)
	}
	path := supervisorroot.ConfigPath(root)
	original := configfixture.ConfigYAML(base)
	if err := configrecord.Create(path, base, original); err != nil {
		t.Fatal(err)
	}
	calls := 0
	guard := generationGuardFunc(func(_ context.Context, _ string, commit func() error) error {
		calls++
		// A generation appearing at the authority boundary revokes repair.
		if err := publishDaemonOnlyIdentity(base, migration.DaemonIdentity{Executable: filepath.Join(base, "pueued"), SHA256: strings.Repeat("a", 64)}); err != nil {
			return err
		}
		return commit()
	})
	if _, _, err := ensurePrivateConfigContext(t.Context(), root, resolution, guard); !errors.Is(err, socketpath.ErrTooLong) || calls != 1 {
		t.Fatalf("repair ignored in-commit generation evidence: calls=%d err=%v", calls, err)
	}
	if got := string(fixturefiles.Read(t, path)); got != original {
		t.Fatal("repair changed config after a generation appeared inside the grant")
	}
}

func TestPrivateGenerationGuardStartMarkerPrecedesNoOrchestration(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	if err := clearPrivateBootstrapPending(fixture.root); err != nil {
		t.Fatal(err)
	}
	fixture.client.options.PrivateGenerationGuard = nil
	if err := fixture.client.startPrivate(t.Context(), fixture.root); !errors.Is(err, ErrInfrastructureOwnerRequired) {
		t.Fatalf("start marker bypassed generation grant: %v", err)
	}
	if pending, err := PrivateBootstrapPending(fixture.root); err != nil || pending {
		t.Fatalf("refused start left a bootstrap marker: pending=%t err=%v", pending, err)
	}
	if _, err := os.Stat(filepath.Join(fixture.base, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused marker reached daemon start: %v", err)
	}
}

func TestPrivatePreparedTargetMismatchRefusesBeforeGenerationGrant(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	binding := fixture.client.Binding()
	if err := commitPrivateDaemonIdentity(fixture.base, binding); err != nil {
		t.Fatal(err)
	}
	if err := publishPrivateMigrationState(fixture.base, fixture.record); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, fixture.root)
	fixture.client.options.PrivateGenerationGuard = nil
	identity := migration.ForBinding(binding)
	err := fixture.client.resumeValidatedPreparedPrivateMigration(t.Context(), fixture.root, fixture.base, binding, true, identity, true, identity, identity, fixture.record)
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("fixed target mismatch did not refuse: %v", err)
	}
	if after := fixturefiles.Tree(t, fixture.root); !reflect.DeepEqual(before, after) {
		t.Fatal("fixed target mismatch erased prepared migration")
	}
}

func TestPrivateGenerationGuardExactReplayAndWarmReadNeedNoGrant(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	binding := fixture.client.Binding()
	data, marshalErr := controlrecord.MarshalCanonical(identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: binding})
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if err := recordfile.Publish(fixture.base, identityrecord.PublicationPath(fixture.root), data); err != nil {
		t.Fatal(err)
	}
	if err := WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		replayed, err := recoverPrivateIdentityPublication(fixture.root)
		if err != nil || !replayed {
			t.Fatalf("exact pending body was not replayed: replayed=%t err=%v", replayed, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := publishPrivateSupervisorBindingIfAbsentContext(t.Context(), fixture.root, binding, nil); err != nil {
		t.Fatalf("equivalent durable binding required a grant: %v", err)
	}
	resolution, err := privateResolution(fixture.client.options)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ensurePrivateConfigContext(t.Context(), fixture.root, resolution, nil); err != nil {
		t.Fatalf("valid existing config required a grant: %v", err)
	}
	if err := publishPrivateMigrationState(fixture.base, fixture.record); err != nil {
		t.Fatal(err)
	}
	if err := publishPrivateMigrationStateContext(t.Context(), fixture.base, fixture.record, nil); err != nil {
		t.Fatalf("exact durable migration required a grant: %v", err)
	}
}

func completedGenerationGuardRecord(fixture generationGuardFixture) migration.Record {
	record := fixture.record
	record.Legacy, record.Successor = record.Successor, record.Legacy
	record.LegacyPID = 123
	record.LegacyProcessStart = "fixture-prior-process"
	record.LegacyShutdownRequested = true
	record.LegacyShutdownDispatched = true
	record.LegacyStopped = true
	return record
}

func TestPrivateGenerationGuardRetirementRunsAfterQuiescence(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	if err := commitPrivateDaemonIdentity(fixture.base, fixture.client.Binding()); err != nil {
		t.Fatal(err)
	}
	if err := fixture.client.PersistPrivateRecoveryBindingContext(t.Context(), fixture.root); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, fixture.root)
	denied := errors.New("resident revoked retirement")
	quiescent := false
	calls := 0
	guard := generationGuardFunc(func(_ context.Context, _ string, _ func() error) error {
		calls++
		if !quiescent {
			t.Error("retirement grant entered before quiescence authorization")
		}
		return denied
	})
	err := retirePrivateRecoveryBinding(t.Context(), fixture.root, fixture.client.Binding(), func(context.Context) error {
		quiescent = true
		return nil
	}, guard)
	if !errors.Is(err, denied) || !quiescent || calls != 1 {
		t.Fatalf("retirement bypassed grant or quiescence: calls=%d quiescent=%t err=%v", calls, quiescent, err)
	}
	if after := fixturefiles.Tree(t, fixture.root); !reflect.DeepEqual(before, after) {
		t.Fatal("denied retirement removed recovery authority")
	}
}

func TestPrivateGenerationGuardCompletionUsesOneCommitAndExactReplay(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	record := completedGenerationGuardRecord(fixture)
	if err := publishPrivateMigrationState(fixture.base, record); err != nil {
		t.Fatal(err)
	}
	calls := 0
	inside := false
	fixture.client.options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, _ string, commit func() error) error {
		calls++
		if inside {
			t.Fatal("completion nested the non-reentrant generation grant")
		}
		inside = true
		defer func() { inside = false }()
		return commit()
	})
	if err := fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, record); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("completion used %d grants, want one identity/history/clear transaction", calls)
	}
	assertGenerationCompletionRecords(t, fixture, record)
	// Recreate only the interrupted compare-and-remove step after the whole
	// completion fact is durable. This cleanup must work without a live grant.
	if err := publishPrivateMigrationState(fixture.base, record); err != nil {
		t.Fatal(err)
	}
	fixture.client.options.PrivateGenerationGuard = nil
	if err := fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, record); err != nil {
		t.Fatalf("exact completed-history replay required a grant: %v", err)
	}
	assertGenerationCompletionRecords(t, fixture, record)
}

func assertGenerationCompletionRecords(t *testing.T, fixture generationGuardFixture, record migration.Record) {
	t.Helper()
	if found, err := generationhistory.Pending(fixture.root); err != nil || found {
		t.Fatalf("completion retained migration intent: found=%t err=%v", found, err)
	}
	if found, err := PrivateBootstrapPending(fixture.root); err != nil || found {
		t.Fatalf("completion retained bootstrap intent: found=%t err=%v", found, err)
	}
	history, found, err := migrationhistory.Read(fixture.base)
	if err != nil || !found || len(history.Migrations) != 1 || history.Migrations[0] != record {
		t.Fatalf("completion lost its exact historical edge: found=%t err=%v", found, err)
	}
	published, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || published != fixture.client.Binding() {
		t.Fatalf("completion did not publish its exact successor: found=%t err=%v", found, err)
	}
}

func TestPrivateGenerationGuardWarmStartAllowsDerivedCleanup(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	if err := commitPrivateDaemonIdentity(fixture.base, fixture.client.Binding()); err != nil {
		t.Fatal(err)
	}
	if err := markPrivateBootstrapPending(fixture.root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.base, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.client.options.PrivateGenerationGuard = nil
	if err := WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		return fixture.client.StartPrivate(ctx, fixture.root)
	}); err != nil {
		t.Fatalf("warm read and identity-derived cleanup required a generation grant: %v", err)
	}
	if pending, err := PrivateBootstrapPending(fixture.root); err != nil || pending {
		t.Fatalf("warm identity did not clear derived bootstrap residue: pending=%t err=%v", pending, err)
	}
	if _, err := os.Stat(filepath.Join(fixture.base, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("warm read started a daemon: %v", err)
	}
}

func TestPrivateGenerationGuardStaleAliasClearRefusesWithoutGrant(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	if err := fixture.client.PersistPrivateRecoveryBindingContext(t.Context(), fixture.root); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, fixture.root)
	denied := errors.New("resident refused stale alias clear")
	calls := 0
	fixture.client.options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, root string, _ func() error) error {
		calls++
		if root != fixture.root {
			t.Error("clear used a different resident operation root")
		}
		return denied
	})
	if err := fixture.client.ClearPrivateRecoveryBindingWithLock(t.Context(), fixture.root, fixture.client.Binding()); !errors.Is(err, denied) || calls != 1 {
		t.Fatalf("stale alias clear bypassed grant: calls=%d err=%v", calls, err)
	}
	fixture.client.options.PrivateGenerationGuard = nil
	if err := fixture.client.ClearPrivateRecoveryBindingWithLock(t.Context(), fixture.root, fixture.client.Binding()); !errors.Is(err, ErrInfrastructureOwnerRequired) {
		t.Fatalf("clear without a resident guard acquired removal authority: %v", err)
	}
	if after := fixturefiles.Tree(t, fixture.root); !reflect.DeepEqual(before, after) {
		t.Fatal("refused stale alias clear changed retained recovery state")
	}
}

func TestPrivateGenerationGuardStaleAliasClearComparesInsideCommit(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	if err := fixture.client.PersistPrivateRecoveryBindingContext(t.Context(), fixture.root); err != nil {
		t.Fatal(err)
	}
	record, found, readErr := recoverybinding.Read(fixture.root)
	if readErr != nil || !found {
		t.Fatalf("read recovery alias: found=%t err=%v", found, readErr)
	}
	replacement := record
	replacement.Supervisor.ConfigDigest = strings.Repeat("b", 64)
	calls := 0
	fixture.client.options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, _ string, commit func() error) error {
		calls++
		data, err := controlrecord.MarshalCanonical(replacement)
		if err != nil {
			return err
		}
		if err := replacePrivateRecord(fixture.base, recoverybinding.RecordPath(fixture.root), data); err != nil {
			return err
		}
		return commit()
	})
	if err := fixture.client.ClearPrivateRecoveryBindingWithLock(t.Context(), fixture.root, fixture.client.Binding()); !errors.Is(err, protocol.ErrBinding) || calls != 1 {
		t.Fatalf("clear ignored changed identity inside grant: calls=%d err=%v", calls, err)
	}
	retained, found, err := recoverybinding.Read(fixture.root)
	if err != nil || !found || retained != replacement {
		t.Fatalf("clear removed another recovery identity: found=%t err=%v", found, err)
	}
	if _, err := os.Stat(record.ConfigPath); err != nil {
		t.Fatalf("clear removed another identity's config: %v", err)
	}
}

func TestPrivateGenerationGuardAbsentAliasClearRemainsWarm(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	fixture.client.options.PrivateGenerationGuard = nil
	for range 2 {
		if err := fixture.client.ClearPrivateRecoveryBindingWithLock(t.Context(), fixture.root, fixture.client.Binding()); err != nil {
			t.Fatalf("absent alias clear required a resident grant: %v", err)
		}
	}
}
