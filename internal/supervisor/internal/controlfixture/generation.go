package controlfixture

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func WriteContinuationFixtureRecord[T any](t *testing.T, path string, record T) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func WriteContinuationGeneration(t *testing.T, fixture ParentMigrationFixture, history []ParentMigrationRecordFixture) {
	t.Helper()
	base := filepath.Dir(fixture.Target.ConfigPath)
	WriteContinuationFixtureRecord(t, filepath.Join(base, "migration-history.json"), struct {
		SchemaVersion int                            `json:"schema_version"`
		Migrations    []ParentMigrationRecordFixture `json:"migrations"`
	}{task.SchemaVersion, history})
	WriteContinuationFixtureRecord(t, filepath.Join(base, "supervisor.identity.json"), struct {
		SchemaVersion int                         `json:"schema_version"`
		Binding       supervisorref.SupervisorRef `json:"binding"`
	}{task.SchemaVersion, fixture.Target})
	WriteContinuationFixtureRecord(t, filepath.Join(base, "daemon.identity.json"), ParentMigrationIdentity(fixture.Target))
}
