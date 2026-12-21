package installedpair

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Require(t *testing.T, binding supervisorref.SupervisorRef, clientPath, daemonPath string) {
	t.Helper()
	if binding.ClientExecutable != clientPath || binding.DaemonExecutable != daemonPath || binding.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || binding.ClientSHA256 != "" || binding.DaemonSHA256 != "" {
		t.Fatalf("migration did not bind selected installed roles: %+v", binding)
	}
}

func RequireCompleted(t *testing.T, transition historicalstate.Transition, clientPath, daemonPath, startsPath string, predecessorPID int) {
	t.Helper()
	published, found, err := bindingrecord.Read(transition.Root)
	if err != nil || !found {
		t.Fatalf("public migration did not publish installed B: found=%t err=%v", found, err)
	}
	Require(t, published, clientPath, daemonPath)
	if complete, completeErr := generationhistory.Complete(transition.Root, published); completeErr != nil || !complete {
		t.Fatalf("public migration did not complete installed B: complete=%t err=%v", complete, completeErr)
	}
	var history generationrecord.MigrationHistory
	historicalstate.Read(t, filepath.Join(transition.Root, ".supervisor", "migration-history.json"), &history)
	if len(history.Migrations) != 1 {
		t.Fatalf("historical migration count = %d, want one A-to-B edge", len(history.Migrations))
	}
	migration := history.Migrations[0]
	historicalstate.RequireDaemonIdentity(t, "historical predecessor", migration.Legacy, transition.Predecessor)
	historicalstate.RequireDaemonIdentity(t, "installed successor", migration.Successor, published)
	if migration.LegacyPID != predecessorPID || !migration.LegacyShutdownDispatched || !migration.LegacyShutdownAcknowledged || !migration.LegacyStopped {
		t.Fatalf("migration lost actual predecessor shutdown evidence: %+v", migration)
	}
	if starts := string(testfile.Read(t, startsPath)); starts != "A\nB\n" {
		t.Fatalf("public migration started an unexpected daemon: %q", starts)
	}
}
