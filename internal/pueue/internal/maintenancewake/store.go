package maintenancewake

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const Name = "queue-maintenance.json"

func Read(base string) (Record, error) {
	path := filepath.Join(base, Name)
	data, err := recordfile.Read(path, protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return Record{SchemaVersion: task.SchemaVersion}, nil
	}
	if err != nil {
		return Record{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read private queue maintenance state: %w", err))
	}
	var record Record
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return Record{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("decode private queue maintenance state: %w", err))
	}
	if record.SchemaVersion != task.SchemaVersion {
		return Record{}, fmt.Errorf("%w: unsupported private queue maintenance schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if !record.validGenerations() {
		return Record{}, fmt.Errorf("%w: invalid private queue maintenance generations", protocol.ErrBinding)
	}
	return record, nil
}

func Write(base string, record Record) error {
	if record.SchemaVersion != task.SchemaVersion || !record.validGenerations() {
		return protocol.ErrConfiguration
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return fmt.Errorf("%w: marshal private queue maintenance state: %w", protocol.ErrConfiguration, err)
	}
	return recordfile.Replace(
		base,
		filepath.Join(base, Name),
		".queue-maintenance-",
		"private queue maintenance state",
		data,
		false,
	)
}
