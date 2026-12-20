package restartintent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// MissingTarget records a restart to a missing selected installation.
func MissingTarget(t *testing.T, original supervisorref.SupervisorRef) {
	t.Helper()
	client := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "missing-accepted", "pueue")
	target := original
	target.ClientExecutable, target.DaemonExecutable = client, filepath.Join(filepath.Dir(client), "pueued")
	target.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	target.ClientSHA256, target.DaemonSHA256 = "", ""
	Write(t, original, target)
}

// Write seeds the exact predecessor and target of a
// historical restart without launching or publishing the target.
func Write(t *testing.T, original, target supervisorref.SupervisorRef) {
	t.Helper()
	record := struct {
		SchemaVersion int `json:"schema_version"`
		Restart       struct {
			Predecessor supervisorref.SupervisorRef `json:"predecessor"`
			Target      supervisorref.SupervisorRef `json:"target"`
		} `json:"restart"`
	}{SchemaVersion: task.SchemaVersion}
	record.Restart.Predecessor, record.Restart.Target = original, target
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(original.ConfigPath), "bootstrap.pending"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
