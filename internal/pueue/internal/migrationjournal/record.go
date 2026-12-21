package migrationjournal

import (
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Path(base string) string {
	return filepath.Join(base, "migration.json")
}

func Read(base string) (record migration.Record, found bool, resultErr error) {
	data, err := recordfile.Read(Path(base), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return migration.Record{}, false, nil
	}
	if err != nil {
		return migration.Record{}, false, prooferr.Classify(protocol.ErrBinding, err)
	}
	record, invalid := migration.DecodeRecord(data)
	if invalid != nil {
		return migration.Record{}, false, migration.DecodeError(invalid)
	}
	if err = validateLoadedPrivateUpgradeRecord(base, record); err != nil {
		return migration.Record{}, false, err
	}
	return record, true, nil
}

func validateLoadedPrivateUpgradeRecord(base string, record migration.Record) error {
	if record.UpgradeGeneration.OperationID != "" {
		u := record.UpgradeGeneration
		bootstrap, found, err := bootstraprecord.Read(filepath.Dir(base))
		if err != nil || !found || bootstrap.DrainV1 == nil {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		drain := *bootstrap.DrainV1
		if !drain.MatchesGeneration(u) {
			return protocol.ErrBinding
		}
	}
	return nil
}

func Marshal(record migration.Record) ([]byte, error) {
	data, invalid := migration.EncodeRecord(record)
	if invalid != nil {
		return nil, migration.EncodeError(invalid)
	}
	return data, nil
}
