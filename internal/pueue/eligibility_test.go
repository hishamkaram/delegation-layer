package pueue

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestPrivateDirectoryAbsenceDoesNotMeanBootstrapEligibility(t *testing.T) {
	for _, state := range []string{"absent", "present", "initial intent", "wrong type", "symlink", "canceled"} {
		t.Run(state, func(t *testing.T) { testPrivateDirectoryAbsence(t, state) })
	}
}

func testPrivateDirectoryAbsence(t *testing.T, state string) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(testsupport.CanonicalTemp(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	pin := mustReadyCurrentPin(t, store.Root)
	path := filepath.Join(store.Root, privatepath.SupervisorDirectory)
	seedPrivateDirectoryState(t, store.Root, path, state)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if state == "canceled" {
		cancel()
	}
	absent, err := PrivateSupervisorDirectoryAbsent(ctx, pin)
	wantFault := state == "wrong type" || state == "symlink" || state == "canceled"
	if absent != (state == "absent") || wantFault != (err != nil) {
		t.Fatalf("private absence incorrectly inferred from %s: absent=%t err=%v", state, absent, err)
	}
	if state == "absent" {
		if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("passive absence initialized private state: %v", err)
		}
	}
}

func seedPrivateDirectoryState(t *testing.T, root, path, state string) {
	t.Helper()
	switch state {
	case "present", "initial intent":
		rootfixture.Directory(t, path)
		if state == "initial intent" {
			fixturefiles.WriteRecord(t, bootstraprecord.Path(root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
		}
	case "wrong type":
		fixturefiles.WriteBytes(t, path, nil)
	case "symlink":
		if err := os.Symlink(testsupport.CanonicalTemp(t), path); err != nil {
			t.Fatal(err)
		}
	}
}

// These stores contain only immutable records/config bytes. They launch no
// daemon and do not claim native process or completed-generation authority.
func TestInitialBootstrapEligibilityAllowsFreshAndOrdinaryInitialIntent(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "ordinary-initial"}[initial], func(t *testing.T) {
			root, _ := generationfixture.New(t)
			if err := os.Remove(filepath.Join(root, privatepath.SupervisorDirectory, "bootstrap.lock")); err != nil {
				t.Fatal(err)
			}
			if initial {
				fixturefiles.WriteRecord(t, bootstraprecord.Path(root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
				fixturefiles.WriteBytes(t, supervisorroot.ConfigPath(root), generationfixture.Config(root, "A"))
			}
			assertInitialBootstrapEligibility(t, root, true, nil)
		})
	}
	missing := filepath.Join(testsupport.CanonicalTemp(t), "not-provisioned")
	eligible, err := PrivateSupervisorInitialBootstrapEligible(missing)
	if err != nil || !eligible {
		t.Fatalf("absent authority was not initial-eligible: eligible=%t err=%v", eligible, err)
	}
	if _, err = os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("eligibility observation provisioned missing state: %v", err)
	}
}

func TestInitialBootstrapEligibilityRejectsPredecessorAuthority(t *testing.T) {
	for _, kind := range []string{
		"published-binding", "orphan-daemon-identity", "migration", "completed-history", "empty-history",
		"identity-publication", "recovery-alias", "recovery-publication", "orphan-recovery-config",
		"pair-restart", "completed-runtime-restart", "drain",
	} {
		t.Run(kind, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			seedInitialBootstrapPredecessor(t, root, bindings, kind)
			assertInitialBootstrapEligibility(t, root, false, nil)
		})
	}
}

func TestInitialBootstrapIntentCannotHideOrphanedPredecessor(t *testing.T) {
	for _, kind := range []string{"orphan-daemon-identity", "completed-history"} {
		t.Run(kind, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			fixturefiles.WriteRecord(t, bootstraprecord.Path(root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
			seedInitialBootstrapPredecessor(t, root, bindings, kind)
			assertInitialBootstrapEligibility(t, root, false, nil)
		})
	}
}

func seedInitialBootstrapPredecessor(t *testing.T, root string, bindings map[string]supervisorref.SupervisorRef, kind string) {
	t.Helper()
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	record := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(bindings["A"]), Successor: migration.ForBinding(bindings["B"]), LegacyPID: 123, LegacyStopped: true}
	switch kind {
	case "published-binding":
		fixturefiles.WriteRecord(t, identityrecord.BindingPath(root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: bindings["A"]})
	case "orphan-daemon-identity":
		fixturefiles.WriteRecord(t, identityrecord.DaemonPath(base), record.Legacy)
	case "migration":
		fixturefiles.WriteRecord(t, migrationjournal.Path(base), record)
	case "completed-history":
		fixturefiles.WriteRecord(t, migrationhistory.Path(base), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{record}})
	case "empty-history":
		fixturefiles.WriteRecord(t, migrationhistory.Path(base), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{}})
	case "identity-publication":
		fixturefiles.WriteRecord(t, identityrecord.PublicationPath(root), identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: bindings["A"]})
	case "recovery-alias", "recovery-publication", "orphan-recovery-config":
		seedInitialBootstrapRecovery(t, root, bindings["A"], kind)
	case "pair-restart", "completed-runtime-restart", "drain":
		seedInitialBootstrapControl(t, root, bindings["A"], kind)
	default:
		t.Fatalf("unknown predecessor fixture %q", kind)
	}
}

func seedInitialBootstrapRecovery(t *testing.T, root string, binding supervisorref.SupervisorRef, kind string) {
	t.Helper()
	data := generationfixture.Config(root, "A")
	record := recoverybinding.Record{SchemaVersion: task.SchemaVersion, Supervisor: binding, ConfigPath: recoverybinding.ConfigPath(root), ConfigSHA256: taskdigest.ComputeSHA256(data)}
	switch kind {
	case "orphan-recovery-config":
		fixturefiles.WriteBytes(t, recoverybinding.ConfigPath(root), data)
	case "recovery-publication":
		fixturefiles.WriteBytes(t, recoverybinding.PendingConfigPath(root), data)
		fixturefiles.WriteRecord(t, recoverybinding.PendingRecordPath(root), recoverybinding.Publication{SchemaVersion: task.SchemaVersion, Binding: record})
	default:
		fixturefiles.WriteBytes(t, record.ConfigPath, data)
		fixturefiles.WriteRecord(t, recoverybinding.RecordPath(root), record)
	}
}

func seedInitialBootstrapControl(t *testing.T, root string, binding supervisorref.SupervisorRef, kind string) {
	t.Helper()
	record := bootstraprecord.Record{SchemaVersion: task.SchemaVersion}
	switch kind {
	case "pair-restart":
		target := binding
		target.ClientExecutable = filepath.Join(root, "new-install", "pueue")
		target.DaemonExecutable = filepath.Join(root, "new-install", "pueued")
		record.Restart = &bootstraprecord.PairRestartIntent{Predecessor: binding, Target: target}
	case "completed-runtime-restart":
		record.RuntimeRestart = &restartrecord.Record{From: "bootstrap-observation-old", Binding: binding, Phase: restartstate.RuntimeRestartReady, OldPID: 101, OldProcessStart: "recorded-old", Successor: "bootstrap-observation-new", NewPID: 102, NewProcessStart: "recorded-new"}
	case "drain":
		pin, err := controlpin.Read(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		record.DrainV1 = &drainrecord.Record{Root: drainread.Subject(pin), Predecessor: binding, OperationID: upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: upgradestate.UpgradeOperationRequired, Phase: upgradestate.UpgradeDraining}
	}
	fixturefiles.WriteRecord(t, bootstraprecord.Path(root), record)
}

func TestInitialBootstrapEligibilityPreservesAuthorityReadFaults(t *testing.T) {
	for _, kind := range []string{"bootstrap", "published", "identity", "migration", "history", "identity-publication", "recovery-record", "recovery-config", "recovery-publication"} {
		t.Run(kind, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			paths := map[string]string{
				"bootstrap": bootstraprecord.Path(root), "published": identityrecord.BindingPath(root),
				"identity":             identityrecord.DaemonPath(filepath.Join(root, privatepath.SupervisorDirectory)),
				"migration":            migrationjournal.Path(filepath.Join(root, privatepath.SupervisorDirectory)),
				"history":              migrationhistory.Path(filepath.Join(root, privatepath.SupervisorDirectory)),
				"identity-publication": identityrecord.PublicationPath(root), "recovery-record": recoverybinding.RecordPath(root), "recovery-config": recoverybinding.ConfigPath(root),
				"recovery-publication": recoverybinding.PendingRecordPath(root),
			}
			if kind == "recovery-config" {
				seedInitialBootstrapRecovery(t, root, bindings["A"], "recovery-alias")
			}
			fixturefiles.WriteBytes(t, paths[kind], []byte("}"))
			assertInitialBootstrapEligibility(t, root, false, protocol.ErrBinding)
		})
	}
}

func TestInitialBootstrapEligibilityPreservesUnreadableRecoveryPublication(t *testing.T) {
	root, _ := generationfixture.New(t)
	rootfixture.Directory(t, recoverybinding.PendingRecordPath(root))
	assertInitialBootstrapEligibility(t, root, false, protocol.ErrConfiguration)
}

func TestInitialBootstrapEligibilityRetainsFaultsAlongsidePredecessor(t *testing.T) {
	root, bindings := generationfixture.New(t)
	seedInitialBootstrapPredecessor(t, root, bindings, "orphan-daemon-identity")
	fixturefiles.WriteRecord(t, bootstraprecord.Path(root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion + 1})
	rootfixture.Directory(t, migrationhistory.Path(filepath.Join(root, privatepath.SupervisorDirectory)))
	before := fixturefiles.Tree(t, root)
	eligible, err := PrivateSupervisorInitialBootstrapEligible(root)
	if eligible || !errors.Is(err, taskfault.ErrUnsupportedSchema) || !errors.Is(err, protocol.ErrConfiguration) || !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("existing authority hid required read faults: eligible=%t err=%v", eligible, err)
	}
	if !maps.Equal(before, fixturefiles.Tree(t, root)) {
		t.Fatal("failed eligibility observation changed existing authority")
	}
}

func TestInitialBootstrapEligibilityRejectsInvalidRoot(t *testing.T) {
	for _, root := range []string{"", "relative-root", "/unclean/../root"} {
		eligible, err := PrivateSupervisorInitialBootstrapEligible(root)
		if eligible || !errors.Is(err, protocol.ErrConfiguration) {
			t.Fatalf("invalid root became bootstrap eligible: root=%q eligible=%t err=%v", root, eligible, err)
		}
	}
}

func assertInitialBootstrapEligibility(t *testing.T, root string, want bool, cause error) {
	t.Helper()
	before := fixturefiles.Tree(t, root)
	eligible, err := PrivateSupervisorInitialBootstrapEligible(root)
	if eligible != want || !errors.Is(err, cause) {
		t.Fatalf("initial bootstrap eligibility: eligible=%t want=%t err=%v wantCause=%v", eligible, want, err, cause)
	}
	if !maps.Equal(before, fixturefiles.Tree(t, root)) {
		t.Fatal("passive eligibility observation changed persisted state")
	}
}
