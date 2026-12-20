package migrationjournal

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func compatibilityMigrationRecord() migration.Record {
	return migration.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy: migration.DaemonIdentity{
			Executable:           "/usr/bin/pueued",
			SHA256:               strings.Repeat("a", 64),
			ConfigPath:           "/state/.supervisor/pueue.yml",
			ConfigDigest:         strings.Repeat("c", 64),
			ResolvedConfigSHA256: strings.Repeat("d", 64),
			Endpoint:             "unix:/state/.supervisor/run/pueue.sock",
		},
		Successor: migration.DaemonIdentity{
			Executable:           "/opt/pueued",
			SHA256:               strings.Repeat("b", 64),
			ConfigPath:           "/state/.supervisor/pueue.yml",
			ConfigDigest:         strings.Repeat("e", 64),
			ResolvedConfigSHA256: strings.Repeat("f", 64),
			Endpoint:             "unix:/state/.supervisor/run/pueue.sock",
		},
		LegacyPID:                4123,
		LegacyProcessStart:       "pid-start-4123",
		LegacyShutdownRequested:  true,
		LegacyShutdownDispatched: true,
		LegacyStopped:            true,
	}
}

func TestPrivateMigrationRecordBytesAndErrorsRemainCompatible(t *testing.T) {
	record := compatibilityMigrationRecord()
	got, err := Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(
		`{"schema_version":1,"legacy":{"executable":"/usr/bin/pueued","sha256":"%s","config_path":"/state/.supervisor/pueue.yml","config_digest":"%s","resolved_config_sha256":"%s","endpoint":"unix:/state/.supervisor/run/pueue.sock"},"successor":{"executable":"/opt/pueued","sha256":"%s","config_path":"/state/.supervisor/pueue.yml","config_digest":"%s","resolved_config_sha256":"%s","endpoint":"unix:/state/.supervisor/run/pueue.sock"},"legacy_pid":4123,"legacy_process_start":"pid-start-4123","legacy_shutdown_requested":true,"legacy_shutdown_dispatched":true,"legacy_stopped":true}`+"\n",
		strings.Repeat("a", 64), strings.Repeat("c", 64), strings.Repeat("d", 64),
		strings.Repeat("b", 64), strings.Repeat("e", 64), strings.Repeat("f", 64),
	)
	if string(got) != want {
		t.Fatalf("migration record bytes changed:\n got: %q\nwant: %q", got, want)
	}

	identical := record
	identical.Successor = identical.Legacy
	_, err = Marshal(identical)
	if err == nil || !errors.Is(err, protocol.ErrConfiguration) || err.Error() != "invalid pueue configuration: private migration identities are identical" {
		t.Fatalf("identical identity error changed: %v", err)
	}

	invalidProcess := record
	invalidProcess.LegacyPID = -1
	_, err = Marshal(invalidProcess)
	if err == nil || !errors.Is(err, protocol.ErrConfiguration) || err.Error() != "invalid pueue configuration: invalid private migration predecessor state" {
		t.Fatalf("invalid process-state error changed: %v", err)
	}
}

func TestPrivateMigrationLoadKeepsUnsupportedSchemaError(t *testing.T) {
	base := t.TempDir()
	record := compatibilityMigrationRecord()
	record.SchemaVersion = task.SchemaVersion + 1
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(Path(base), data, 0o600); err != nil {
		t.Fatal(err)
	}

	_, found, err := Read(base)
	want := fmt.Sprintf("%v: unsupported private migration journal schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	if found || err == nil || !errors.Is(err, taskfault.ErrUnsupportedSchema) || errors.Is(err, protocol.ErrBinding) || err.Error() != want {
		t.Fatalf("unsupported-schema load contract changed: found=%t err=%v want=%q", found, err, want)
	}
}
