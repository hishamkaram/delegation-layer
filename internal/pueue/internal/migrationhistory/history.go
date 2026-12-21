package migrationhistory

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Path(base string) string {
	return filepath.Join(base, "migration-history.json")
}

func Read(base string) (history migration.History, found bool, resultErr error) {
	data, err := recordfile.Read(Path(base), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return migration.History{}, false, nil
	}
	if err != nil {
		return migration.History{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	history, invalid := migration.DecodeHistory(data)
	if invalid != nil {
		return migration.History{}, false, migration.HistoryDecodeError(invalid)
	}
	return history, true, nil
}

func PrepareAppend(base string, record migration.Record) (data []byte, present bool, err error) {
	if _, err = migrationjournal.Marshal(record); err != nil {
		return nil, false, err
	}
	if err = migration.HistoryDecodeError(migration.ValidateHistoryRecord(record)); err != nil {
		return nil, false, err
	}
	history, found, err := Read(base)
	if err != nil {
		return nil, false, err
	}
	return appendRecord(history, found, record)
}

func appendRecord(history migration.History, found bool, record migration.Record) (data []byte, present bool, err error) {
	if !found {
		history = migration.History{SchemaVersion: task.SchemaVersion}
	}
	for _, existing := range history.Migrations {
		if existing == record {
			return nil, true, nil
		}
	}
	history.Migrations = append(history.Migrations, record)
	data, invalid := migration.EncodeHistory(history)
	if invalid != nil {
		return nil, false, migration.HistoryEncodeError(invalid)
	}
	return data, false, nil
}
