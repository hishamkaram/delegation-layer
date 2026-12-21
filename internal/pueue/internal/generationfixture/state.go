package generationfixture

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func New(t *testing.T) (string, map[string]supervisorref.SupervisorRef) {
	t.Helper()
	_, root := rootfixture.Roots(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	rootfixture.Directory(t, base)
	// The lease may open this existing lock, but resolution must publish no
	// records. No inspection group journal or runnable executable is seeded.
	fixturefiles.WriteBytes(t, filepath.Join(base, "bootstrap.lock"), nil)
	bindings := make(map[string]supervisorref.SupervisorRef)
	for _, name := range []string{"A", "B", "C", "X"} {
		binding := testsupport.ValidBinding()
		binding.ConfigPath = supervisorroot.ConfigPath(root)
		binding.ConfigDigest = taskdigest.ComputeSHA256(Config(root, name))
		binding.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("resolved " + name))
		binding.Endpoint = "unix:" + filepath.Join(base, "run", name+".sock")
		binding.ClientExecutable = filepath.Join(base, "removed-"+name, "pueue")
		binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
		binding.ClientSHA256 = ""
		binding.DaemonExecutable = filepath.Join(base, "removed-"+name, "pueued")
		binding.DaemonSHA256 = ""
		bindings[name] = binding
	}
	return root, bindings
}

func Config(root, name string) []byte {
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	return []byte(strings.ReplaceAll(configfixture.ConfigYAML(base), filepath.Join(base, "run", "pueue.sock"), filepath.Join(base, "run", name+".sock")))
}

func SeedHistory(t *testing.T, root string, bindings map[string]supervisorref.SupervisorRef, edges [][2]string, published string) {
	t.Helper()
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	history := migrationrecord.History{SchemaVersion: task.SchemaVersion}
	for index, edge := range edges {
		migration := migrationrecord.Record{
			SchemaVersion: task.SchemaVersion,
			Legacy:        migrationrecord.ForBinding(bindings[edge[0]]),
			Successor:     migrationrecord.ForBinding(bindings[edge[1]]),
			LegacyPID:     101 + index,
			LegacyStopped: true,
		}
		if _, err := migrationjournal.Marshal(migration); err != nil {
			t.Fatal(err)
		}
		history.Migrations = append(history.Migrations, migration)
	}
	fixturefiles.WriteRecord(t, migrationhistory.Path(base), history)
	current := bindings[published]
	fixturefiles.WriteRecord(t, identityrecord.BindingPath(root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: current})
	fixturefiles.WriteRecord(t, identityrecord.DaemonPath(base), migrationrecord.ForBinding(current))
	fixturefiles.WriteBytes(t, current.ConfigPath, Config(root, published))
	if complete, err := generationhistory.Complete(root, current); err != nil || !complete {
		t.Fatalf("published fixture is incomplete: complete=%t err=%v", complete, err)
	}
}

func Block(t *testing.T, root string, bindings map[string]supervisorref.SupervisorRef, blocker string) {
	t.Helper()
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	switch blocker {
	case "migration journal":
		fixturefiles.WriteRecord(t, migrationjournal.Path(base), migrationrecord.Record{
			SchemaVersion: task.SchemaVersion, Legacy: migrationrecord.ForBinding(bindings["A"]),
			Successor: migrationrecord.ForBinding(bindings["B"]), LegacyPID: 101, LegacyStopped: true,
		})
	case "identity publication":
		fixturefiles.WriteRecord(t, identityrecord.PublicationPath(root), identityrecord.Publication{SchemaVersion: task.SchemaVersion, Binding: bindings["B"]})
	case "recovery alias":
		config := Config(root, "A")
		fixturefiles.WriteBytes(t, recoverybinding.ConfigPath(root), config)
		fixturefiles.WriteRecord(t, recoverybinding.RecordPath(root), recoverybinding.Record{
			SchemaVersion: task.SchemaVersion, Supervisor: bindings["A"],
			ConfigPath: recoverybinding.ConfigPath(root), ConfigSHA256: taskdigest.ComputeSHA256(config),
		})
	case "bootstrap journal":
		fixturefiles.WriteRecord(t, bootstraprecord.Path(root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
	default:
		t.Fatalf("unknown publication blocker %q", blocker)
	}
}
