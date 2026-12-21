package groupfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func UnpreparedMigrationFixture(t *testing.T) (controlfixture.ParentMigrationFixture, *pueue.Client) {
	t.Helper()
	f := controlfixture.NewSavedControlFixture(t)
	f.Legacy = f.Target
	f.Legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("closed historical migration configuration"))
	f.Legacy.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("closed historical resolved configuration"))
	base := filepath.Dir(f.Target.ConfigPath)
	for _, name := range []string{"data", "run"} {
		if err := os.MkdirAll(filepath.Join(base, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "bootstrap.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	controlfixture.WriteContinuationGeneration(t, f, []controlfixture.ParentMigrationRecordFixture{{SchemaVersion: task.SchemaVersion, Legacy: controlfixture.ParentMigrationIdentity(f.Legacy), Successor: controlfixture.ParentMigrationIdentity(f.Target), LegacyPID: 12345, LegacyStopped: true}})
	generationfixture.WriteGenerationGroup(t, f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, f.Legacy))
	client, err := pueue.NewClient(f.Target, f.Options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	return f, client
}
