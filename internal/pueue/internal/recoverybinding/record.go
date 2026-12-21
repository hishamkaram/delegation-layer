package recoverybinding

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	ConfigName        = "legacy-pueue.yml"
	RecordName        = "legacy-supervisor.json"
	PendingConfigName = "legacy-pueue.pending"
	PendingRecordName = "legacy-supervisor.pending.json"
)

// privateRecoveryBindingRecord preserves the runtime config needed by queued
// work while a legacy supervisor is deliberately left alive. The task record
// remains immutable; this root-scoped record is the bounded runtime alias that
// lets those workers reconnect to the exact legacy endpoint.
type Record struct {
	SchemaVersion int                         `json:"schema_version"`
	Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
	ConfigPath    string                      `json:"config_path"`
	ConfigSHA256  string                      `json:"config_sha256"`
}

type Publication struct {
	SchemaVersion int    `json:"schema_version"`
	Binding       Record `json:"binding"`
}

func ConfigPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, ConfigName)
}

func RecordPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, RecordName)
}

func PendingConfigPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, PendingConfigName)
}

func PendingRecordPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, PendingRecordName)
}

// privateRecoveryAlias is a validated recovery alias: its durable record and
// the effective-config digest its own bytes resolve to under the saved
// binding's resolution. The digest is computed on every read, never persisted.
type Alias struct {
	Record          Record
	EffectiveSHA256 string
}

// Matches reports whether the alias stands for binding: the same logical
// saved identity, and alias bytes whose effective config equals the saved
// effective config. Equivalent reserialized bytes match; any other config
// change does not.
func (alias Alias) Matches(binding supervisorref.SupervisorRef) bool {
	return supervisorref.SameSupervisorIdentity(alias.Record.Supervisor, binding) && alias.EffectiveSHA256 == binding.ResolvedConfigSHA256
}

func DecodePublication(stateRoot string, pendingData []byte) (Record, error) {
	var pending Publication
	if err := controlrecord.DecodeStrict(pendingData, &pending); err != nil {
		return Record{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("decode legacy recovery publication: %w", err))
	}
	if pending.SchemaVersion != task.SchemaVersion {
		return Record{}, fmt.Errorf("%w: legacy recovery publication schema %d", taskfault.ErrUnsupportedSchema, pending.SchemaVersion)
	}
	record := pending.Binding
	if err := Validate(stateRoot, record); err != nil {
		return Record{}, err
	}
	return record, nil
}

func Read(stateRoot string) (Record, bool, error) {
	var record Record
	data, err := recordfile.Read(RecordPath(stateRoot), protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return record, false, nil
	}
	if err != nil {
		return record, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read legacy recovery binding: %w", err))
	}
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return record, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("decode legacy recovery binding: %w", err))
	}
	if err = Validate(stateRoot, record); err != nil {
		return record, false, err
	}
	return record, true, nil
}

func Validate(stateRoot string, record Record) error {
	if record.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: legacy recovery binding schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot {
		return protocol.ErrConfiguration
	}
	if err := generationref.ValidateSaved(record.Supervisor); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("validate legacy recovery supervisor: %w", err))
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, record.Supervisor.ConfigPath) || record.ConfigPath != ConfigPath(stateRoot) {
		return fmt.Errorf("%w: legacy recovery binding is outside its state root", protocol.ErrBinding)
	}
	if err := taskdigest.ValidateSHA256(record.ConfigSHA256); err != nil {
		return prooferr.Classify(protocol.ErrBinding, fmt.Errorf("legacy recovery config digest: %w", err))
	}
	return nil
}
