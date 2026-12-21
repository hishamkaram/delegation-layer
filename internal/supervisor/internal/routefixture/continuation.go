package routefixture

import (
	"os"
	"path/filepath"
	"testing"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// These immutable generation records model a settled component boundary. The
// finite status scripts and records grant no native daemon or resident authority.
func NewWarmContinuationFixture(t *testing.T) (controlfixture.ParentMigrationFixture, infrabinding.SavedBindingSource) {
	t.Helper()
	fixture := controlfixture.NewSavedControlFixture(t)
	fixture.Legacy = controlfixture.ParentMigrationPair(t, fixture, "predecessor")
	config, err := os.ReadFile(fixture.Legacy.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	fixture.Legacy.ConfigDigest = taskdigest.ComputeSHA256(append(config, []byte("\n# predecessor configuration\n")...))
	base := filepath.Dir(fixture.Target.ConfigPath)
	for _, name := range []string{"data", "run"} {
		if err := os.MkdirAll(filepath.Join(base, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "bootstrap.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	controlfixture.WriteContinuationGeneration(t, fixture, []controlfixture.ParentMigrationRecordFixture{{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(fixture.Legacy), Successor: controlfixture.ParentMigrationIdentity(fixture.Target), LegacyPID: 12345, LegacyStopped: true}})
	return fixture, RoutedMetadataSource(t, fixture, fixture.Legacy)
}
