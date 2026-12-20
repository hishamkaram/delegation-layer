package schedulingfixture

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/schedulingrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Write seeds the persisted v4 input for app consumers.
func Write(root string, binding supervisorref.SupervisorRef, capability pueue.StagedLaunchCapability) error {
	record := struct {
		SchemaVersion int                          `json:"schema_version"`
		Revision      string                       `json:"revision"`
		Supervisor    supervisorref.SupervisorRef  `json:"supervisor"`
		StagedLaunch  pueue.StagedLaunchCapability `json:"staged_launch"`
	}{task.SchemaVersion, "unlimited-v4", binding, capability}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return err
	}
	return schedulingrecord.Replace(root, data)
}
