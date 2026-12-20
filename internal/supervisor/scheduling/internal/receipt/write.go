package receipt

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/schedulingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Publish(stateRoot string, binding supervisorref.SupervisorRef, capability pueue.StagedLaunchCapability) error {
	if !supervisorroot.IsPrivateConfig(stateRoot, binding.ConfigPath) {
		return queueprotocol.ErrConfiguration
	}
	if err := schedulingreceipt.ValidateBinding(binding); err != nil {
		return errors.Join(queueprotocol.ErrConfiguration, err)
	}
	if !capability.AddStashed || !capability.EnqueueByID {
		return errors.Join(queueprotocol.ErrConfiguration, pueue.ErrStagedCapability)
	}
	data, err := controlrecord.MarshalCanonical(schedulingreceipt.Record{
		SchemaVersion: task.SchemaVersion,
		Revision:      schedulingreceipt.Revision,
		Supervisor:    binding,
		StagedLaunch:  capability,
	})
	if err != nil {
		return errors.Join(queueprotocol.ErrConfiguration, err)
	}
	return schedulingrecord.Replace(stateRoot, data)
}
