package controlfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func WriteContinuationAlias(t *testing.T, fixture ParentMigrationFixture, binding supervisorref.SupervisorRef) {
	t.Helper()
	base := filepath.Dir(binding.ConfigPath)
	config, err := os.ReadFile(binding.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if binding.ConfigDigest != taskdigest.ComputeSHA256(config) {
		config = append(config, []byte("\n# predecessor configuration\n")...)
	}
	path := filepath.Join(base, "legacy-pueue.yml")
	if err = os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	WriteContinuationFixtureRecord(t, filepath.Join(base, "legacy-supervisor.json"), struct {
		SchemaVersion int                         `json:"schema_version"`
		Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
		ConfigPath    string                      `json:"config_path"`
		ConfigSHA256  string                      `json:"config_sha256"`
	}{task.SchemaVersion, binding, path, taskdigest.ComputeSHA256(config)})
	if observed, found, readErr := recoveryalias.Read(fixture.Store.Root); readErr != nil || !found || observed != binding {
		t.Fatalf("invalid historical recovery alias fixture: %v", readErr)
	}
}
