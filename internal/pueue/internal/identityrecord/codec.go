package identityrecord

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type Binding struct {
	SchemaVersion int                         `json:"schema_version"`
	Binding       supervisorref.SupervisorRef `json:"binding"`
}

type Publication struct {
	SchemaVersion int                         `json:"schema_version"`
	Binding       supervisorref.SupervisorRef `json:"binding"`
}

func DecodeBinding(stateRoot string, data []byte) (supervisorref.SupervisorRef, error) {
	var record Binding
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		return supervisorref.SupervisorRef{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	if record.SchemaVersion != task.SchemaVersion {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: unsupported private supervisor binding schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if err := supervisorref.ValidateFreshSupervisorRef(record.Binding); err != nil {
		return supervisorref.SupervisorRef{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, record.Binding.ConfigPath) {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: private supervisor binding is outside its state root", protocol.ErrBinding)
	}
	return record.Binding, nil
}

func DecodePublication(stateRoot string, data []byte) (Publication, error) {
	var pending Publication
	if err := controlrecord.DecodeStrict(data, &pending); err != nil {
		return pending, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("decode private identity publication: %w", err))
	}
	if pending.SchemaVersion != task.SchemaVersion {
		return pending, fmt.Errorf("%w: unsupported private identity publication schema %d", taskfault.ErrUnsupportedSchema, pending.SchemaVersion)
	}
	if !supervisorroot.IsPrivateConfig(stateRoot, pending.Binding.ConfigPath) {
		return pending, fmt.Errorf("%w: private identity publication is outside its state root", protocol.ErrBinding)
	}
	if err := generationref.Validate(pending.Binding); err != nil {
		return pending, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("validate private identity publication: %w", err))
	}
	identity := migration.ForBinding(pending.Binding)
	if err := migration.CheckDaemonIdentity(identity); err != nil {
		return pending, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("validate private identity publication daemon: %w", err))
	}
	return pending, nil
}
