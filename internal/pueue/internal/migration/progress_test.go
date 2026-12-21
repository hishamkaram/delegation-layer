package migration_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestUpgradeMigrationFrozenProgressBytes(t *testing.T) {
	for index, phase := range []string{"prepared", "shutdown_requested", "shutdown_dispatched", "predecessor_closed", "accepted_start", "birth_recorded", "completed"} {
		t.Run(phase, func(t *testing.T) {
			data, err := os.ReadFile(frozenProgressPath(phase))
			if err != nil {
				t.Fatal(err)
			}
			record, invalid := migration.DecodeRecord(data)
			if invalid != nil {
				t.Fatal(invalid)
			}
			if record.Legacy != record.Successor || record.UpgradeGeneration.OperationID == "" || record.LegacyStopped != (index >= 3) || record.UpgradeGeneration.AcceptedStart != (index >= 4) || record.UpgradeGeneration.Completed != (index >= 6) {
				t.Fatal("frozen progress decoded a different transition")
			}
			encoded, invalid := migration.EncodeRecord(record)
			if invalid != nil || !bytes.Equal(encoded, data) {
				t.Fatalf("frozen upgrade migration encoding changed: invalid=%v", invalid)
			}
			ordinary := record
			ordinary.UpgradeGeneration = migration.UpgradeGeneration{}
			if _, invalid = migration.EncodeRecord(ordinary); invalid == nil || invalid.Code != migration.ViolationIdenticalIdentity {
				t.Fatal("ordinary migration accepted equal identities")
			}
		})
	}
}

func TestUpgradeMigrationHistoryRejectsDuplicateOperationWinners(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "upgrade-v1", "completed.json"))
	if err != nil {
		t.Fatal(err)
	}
	record, invalid := migration.DecodeRecord(data)
	if invalid != nil {
		t.Fatal(invalid)
	}
	if _, invalid = migration.EncodeHistory(migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{record, record}}); invalid == nil {
		t.Fatal("history admitted two winners for the same operation")
	}
	record.UpgradeGeneration.Completed = false
	if _, invalid = migration.EncodeHistory(migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{record}}); invalid == nil {
		t.Fatal("history admitted unverified upgrade completion")
	}
}

func TestUpgradeFreshBirthUsesCanonicalBootIdentity(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "upgrade-v1", "completed.json"))
	if err != nil {
		t.Fatal(err)
	}
	record, invalid := migration.DecodeRecord(data)
	if invalid != nil {
		t.Fatal(invalid)
	}
	record.UpgradeGeneration.LegacyBootID = "linux:aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	record.UpgradeGeneration.SuccessorBootID = "linux:AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA"
	record.UpgradeGeneration.SuccessorPID = record.LegacyPID
	record.UpgradeGeneration.SuccessorProcessStart = record.LegacyProcessStart
	if _, invalid = migration.EncodeRecord(record); invalid == nil {
		t.Fatal("canonical same-boot predecessor was accepted as a fresh birth")
	}
}

func frozenProgressPath(phase string) string {
	if stage, shutdown := strings.CutPrefix(phase, "shutdown_"); shutdown {
		return filepath.Join("testdata", "upgrade-v1", "shutdown", stage+".json")
	}
	return filepath.Join("testdata", "upgrade-v1", phase+".json")
}
