package generationhistory_test

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestObservePrivateMigrationPhaseReadsValidatedProgress(t *testing.T) {
	for _, test := range []struct {
		name                           string
		requested, dispatched, stopped bool
		want                           generationhistory.PrivateMigrationPhase
	}{
		{"accepted", false, false, false, generationhistory.PrivateMigrationAccepted},
		{"requested", true, false, false, generationhistory.PrivateMigrationPredecessorShutdownRequested},
		{"dispatched", false, true, false, generationhistory.PrivateMigrationPredecessorShutdownDispatched},
		{"requested_dispatched", true, true, false, generationhistory.PrivateMigrationPredecessorShutdownDispatched},
		{"stopped", false, false, true, generationhistory.PrivateMigrationPredecessorStopped},
		{"requested_stopped", true, false, true, generationhistory.PrivateMigrationPredecessorStopped},
		{"dispatched_stopped", false, true, true, generationhistory.PrivateMigrationPredecessorStopped},
		{"all_flags", true, true, true, generationhistory.PrivateMigrationPredecessorStopped},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			record := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(bindings["A"]), Successor: migration.ForBinding(bindings["B"]), LegacyPID: 123, LegacyProcessStart: "fixture-native-start", LegacyShutdownRequested: test.requested, LegacyShutdownDispatched: test.dispatched, LegacyStopped: test.stopped}
			fixturefiles.WriteRecord(t, migrationjournal.Path(filepath.Join(root, privatepath.SupervisorDirectory)), record)
			before := fixturefiles.Tree(t, root)
			phase, found, err := generationhistory.ObservePrivateMigrationPhase(root)
			if err != nil || !found || phase != test.want {
				t.Fatalf("migration phase: phase=%q found=%t want=%q err=%v", phase, found, test.want, err)
			}
			if !maps.Equal(before, fixturefiles.Tree(t, root)) {
				t.Fatal("passive migration phase observation changed state")
			}
		})
	}
}

func TestObservePrivateMigrationPhasePreservesMissingRootAndJournal(t *testing.T) {
	root := filepath.Join(testsupport.CanonicalTemp(t), "missing-root")
	if phase, found, err := generationhistory.ObservePrivateMigrationPhase(root); err != nil || found || phase != "" {
		t.Fatalf("missing root became migration state: phase=%q found=%t err=%v", phase, found, err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive observer created missing root: %v", err)
	}
	root, _ = generationfixture.New(t)
	if err := os.Remove(filepath.Join(root, privatepath.SupervisorDirectory, "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, root)
	if phase, found, err := generationhistory.ObservePrivateMigrationPhase(root); err != nil || found || phase != "" {
		t.Fatalf("missing journal became migration state: phase=%q found=%t err=%v", phase, found, err)
	}
	if !maps.Equal(before, fixturefiles.Tree(t, root)) {
		t.Fatal("passive observer created a lock or journal")
	}
}

func TestObservePrivateMigrationPhaseRejectsInvalidRoot(t *testing.T) {
	for _, root := range []string{"", "relative-root", "/not-clean/../root"} {
		phase, found, err := generationhistory.ObservePrivateMigrationPhase(root)
		var recovery *recoveryfault.PrivateRecoveryError
		if phase != "" || found || !errors.Is(err, protocol.ErrConfiguration) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || errors.As(err, &recovery) {
			t.Fatalf("invalid root changed configuration contract: root=%q phase=%q found=%t err=%v", root, phase, found, err)
		}
	}
}

func TestObservePrivateMigrationPhasePreservesStoreFaults(t *testing.T) {
	for _, test := range []struct {
		name    string
		payload string
		cause   error
	}{
		{"malformed JSON", "}", protocol.ErrBinding},
		{"incomplete record", `{"schema_version":1}`, protocol.ErrBinding},
		{"unsupported schema", "", taskfault.ErrUnsupportedSchema},
		{"invalid identity", "", protocol.ErrBinding},
		{"unreadable journal", "", protocol.ErrConfiguration},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := materializePrivateMigrationReaderFault(t, test.name, test.payload)
			before := fixturefiles.Tree(t, root)
			phase, found, err := generationhistory.ObservePrivateMigrationPhase(root)
			assertMigrationPhaseReadFault(t, phase, found, err, test.cause)
			if test.name == "malformed JSON" {
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) {
					t.Fatalf("migration observation lost JSON cause: %v", err)
				}
			}
			if !maps.Equal(before, fixturefiles.Tree(t, root)) {
				t.Fatal("faulted passive observation changed persisted state")
			}
		})
	}
}

func TestObservePrivateMigrationPhaseRejectsImpossibleProcessState(t *testing.T) {
	root, bindings := generationfixture.New(t)
	record := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(bindings["A"]), Successor: migration.ForBinding(bindings["B"]), LegacyStopped: true}
	fixturefiles.WriteRecord(t, migrationjournal.Path(filepath.Join(root, privatepath.SupervisorDirectory)), record)
	before := fixturefiles.Tree(t, root)
	phase, found, err := generationhistory.ObservePrivateMigrationPhase(root)
	assertMigrationPhaseReadFault(t, phase, found, err, protocol.ErrBinding)
	if !maps.Equal(before, fixturefiles.Tree(t, root)) {
		t.Fatal("invalid process observation repaired its journal")
	}
}

func assertMigrationPhaseReadFault(t *testing.T, phase generationhistory.PrivateMigrationPhase, found bool, err, cause error) {
	t.Helper()
	var recovery *recoveryfault.PrivateRecoveryError
	if phase != "" || found || !errors.As(err, &recovery) || recovery.ReasonCode != "state_unreadable" || !errors.Is(err, cause) || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("migration phase read lost persisted fault: phase=%q found=%t err=%v", phase, found, err)
	}
}
