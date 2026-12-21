package historicalstate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Transition is the expected predecessor and successor at one test root.
type Transition struct {
	Root                   string
	Predecessor, Successor supervisorref.SupervisorRef
}

func (transition Transition) RequireRecovered(t *testing.T) {
	t.Helper()
	transition.RequireComplete(t)
	transition.requireGenerations(t)
	transition.RequireRetiredJournal(t)
	transition.RequireHistory(t)
	transition.RequireActive(t)
	transition.RequireDaemon(t)
}

func (transition Transition) RequireComplete(t *testing.T) {
	t.Helper()
	complete, err := generationhistory.Complete(transition.Root, transition.Successor)
	if err != nil || !complete {
		t.Fatalf("successor generation is not complete: complete=%t err=%v", complete, err)
	}
	pending, err := generationhistory.Pending(transition.Root)
	if err != nil || pending {
		t.Fatalf("historical recovery left migration journal pending=%t err=%v", pending, err)
	}
}

func (transition Transition) requireGenerations(t *testing.T) {
	t.Helper()
	for name, binding := range map[string]supervisorref.SupervisorRef{"predecessor": transition.Predecessor, "successor": transition.Successor} {
		matched, matchErr := generationhistory.Matches(transition.Root, binding)
		if matchErr != nil || !matched {
			t.Fatalf("%s generation is not retained in completed state: matched=%t err=%v", name, matched, matchErr)
		}
	}
}

func (transition Transition) RequireRetiredJournal(t *testing.T) {
	t.Helper()
	migrationPath := filepath.Join(transition.Root, ".supervisor", "migration.json")
	if _, err := os.Stat(migrationPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed historical operation created migration journal: %v", err)
	}
}

func (transition Transition) RequireHistory(t *testing.T) {
	t.Helper()
	base := filepath.Join(transition.Root, ".supervisor")
	var history generationrecord.MigrationHistory
	Read(t, filepath.Join(base, "migration-history.json"), &history)
	if history.SchemaVersion != task.SchemaVersion || len(history.Migrations) != 1 {
		t.Fatalf("unexpected completed migration history: %+v", history)
	}
	migration := history.Migrations[0]
	RequireDaemonIdentity(t, "legacy migration history", migration.Legacy, transition.Predecessor)
	RequireDaemonIdentity(t, "successor migration history", migration.Successor, transition.Successor)
	if !migration.LegacyShutdownDispatched || !migration.LegacyShutdownAcknowledged || !migration.LegacyStopped || migration.LegacyPID <= 0 {
		t.Fatalf("migration history did not record a stopped predecessor: %+v", migration)
	}
}

func (transition Transition) RequireActive(t *testing.T) {
	t.Helper()
	base := filepath.Join(transition.Root, ".supervisor")
	var active generationrecord.BindingRecord
	Read(t, filepath.Join(base, "supervisor.identity.json"), &active)
	if active.SchemaVersion != task.SchemaVersion || active.Binding.ClientExecutable != transition.Successor.ClientExecutable || active.Binding.DaemonExecutable != transition.Successor.DaemonExecutable || !supervisorref.SameSupervisorIdentity(active.Binding, transition.Successor) {
		t.Fatalf("active supervisor identity is not successor B: %+v want=%+v", active.Binding, transition.Successor)
	}
}

func (transition Transition) RequireDaemon(t *testing.T) {
	t.Helper()
	base := filepath.Join(transition.Root, ".supervisor")
	var daemon generationrecord.DaemonIdentity
	Read(t, filepath.Join(base, "daemon.identity.json"), &daemon)
	if daemon.ExecutableIdentity != transition.Successor.ExecutableIdentity || daemon.Executable != transition.Successor.DaemonExecutable || daemon.SHA256 != transition.Successor.DaemonSHA256 {
		t.Fatalf("active daemon provenance is not successor B: %+v want identity=%q executable=%q sha=%q", daemon, transition.Successor.ExecutableIdentity, transition.Successor.DaemonExecutable, transition.Successor.DaemonSHA256)
	}
}
