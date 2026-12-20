package receipts

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func New(root string, binding supervisorref.SupervisorRef, runner string) (Record, string, error) {
	receipt := Record{
		SchemaVersion:      task.SchemaVersion,
		Revision:           Revision,
		Supervisor:         binding,
		RunnerExecutable:   runner,
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
	if err := validate(root, receipt); err != nil {
		return Record{}, "", err
	}
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		return Record{}, "", err
	}
	return receipt, "r-" + taskdigest.ComputeSHA256(data)[:48] + ".json", nil
}
