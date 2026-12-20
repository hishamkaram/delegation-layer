package callbackfault

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func Damage(t *testing.T, root string, predecessor supervisorref.SupervisorRef, name string) {
	t.Helper()
	path := filepath.Join(root, ".supervisor", "legacy-supervisor.json")
	switch name {
	case "corrupt head":
		path = filepath.Join(root, "inspection-group", "request.json")
	case "corrupt private binding":
		path = filepath.Join(root, ".supervisor", "supervisor.identity.json")
	case "missing history", "corrupt history":
		path = filepath.Join(root, ".supervisor", "migration-history.json")
	}
	original := testfile.Read(t, path)
	t.Cleanup(func() {
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	if name == "missing history" {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return
	}
	replacement := []byte("not-json\n")
	if name == "different alias identity" {
		var record struct {
			SchemaVersion int                         `json:"schema_version"`
			Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
			ConfigPath    string                      `json:"config_path"`
			ConfigSHA256  string                      `json:"config_sha256"`
		}
		if err := controlrecord.DecodeStrict(original, &record); err != nil {
			t.Fatal(err)
		}
		config := testfile.Read(t, record.ConfigPath)
		record.Supervisor.ConfigDigest = taskdigest.ComputeSHA256(append(config, []byte("\n# distinct historical config\n")...))
		var err error
		replacement, err = controlrecord.MarshalCanonical(record)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, replacement, 0o600); err != nil {
		t.Fatal(err)
	}
	if name == "different alias identity" {
		alias, found, err := recoveryalias.Read(root)
		if err != nil || !found || supervisorref.SameSupervisorIdentity(alias, predecessor) {
			t.Fatalf("fixture did not create a valid different-identity alias: found=%t err=%v", found, err)
		}
	}
}

func RequireCause(t *testing.T, name string, err error) {
	t.Helper()
	if name == "different alias identity" {
		causeassert.Require(t, "different-identity alias", err, queueprotocol.ErrPrivateSupervisorMigrationRequired)
		return
	}
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("corrupt predecessor record lost its read error: %v", err)
	}
}
