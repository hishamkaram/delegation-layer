package configfixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func AddIncompleteArtifact(t *testing.T, stateRoot, base, artifact string) {
	t.Helper()
	if addIncompletePrivatePathArtifact(t, base, artifact) {
		return
	}
	switch artifact {
	case "":
		return
	case "identity":
		data, err := controlrecord.MarshalCanonical(migration.DaemonIdentity{
			Executable: "/bin/sh",
			SHA256:     strings.Repeat("a", 64),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = recordfile.Publish(base, identityrecord.DaemonPath(base), data); err != nil {
			t.Fatal(err)
		}
	case "recovery":
		if err := os.WriteFile(recoverybinding.PendingConfigPath(stateRoot), []byte("retained"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "history":
		data, err := controlrecord.MarshalCanonical(migration.History{
			SchemaVersion: task.SchemaVersion,
			Migrations:    []migration.Record{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = recordfile.Publish(base, migrationhistory.Path(base), data); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown incomplete-config artifact %q", artifact)
	}
}

func addIncompletePrivatePathArtifact(t *testing.T, base, artifact string) bool {
	t.Helper()
	switch artifact {
	case "endpoint":
		if err := os.WriteFile(filepath.Join(base, "s"), []byte("retained"), 0o600); err != nil {
			t.Fatal(err)
		}
		return true
	case "runtime":
		if err := os.Mkdir(filepath.Join(base, "run"), 0o700); err != nil {
			t.Fatal(err)
		}
		return true
	case "data":
		if err := os.Mkdir(filepath.Join(base, "data"), 0o700); err != nil {
			t.Fatal(err)
		}
		return true
	default:
		return false
	}
}
