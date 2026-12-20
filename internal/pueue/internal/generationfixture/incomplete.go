package generationfixture

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func MissingConfig(t *testing.T, root string, bindings map[string]supervisorref.SupervisorRef, record string) {
	t.Helper()
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	switch record {
	case "daemon identity":
		fixturefiles.WriteRecord(t, identityrecord.DaemonPath(base), migration.ForBinding(bindings["A"]))
	case "binding":
		fixturefiles.WriteRecord(t, identityrecord.BindingPath(root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: bindings["A"]})
	case "migration journal", "identity publication":
		Block(t, root, bindings, record)
	case "history":
		fixturefiles.WriteRecord(t, migrationhistory.Path(base), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{}})
	case "unreadable binding":
		fixturefiles.WriteBytes(t, identityrecord.BindingPath(root), []byte("{"))
	default:
		t.Fatalf("unknown missing-config generation fixture %q", record)
	}
}
