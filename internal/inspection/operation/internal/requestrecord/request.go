package requestrecord

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ValidateGroup(root string, record contract.RequestRecord) error {
	if err := contract.ValidateRequestGroup(record); err != nil {
		return err
	}
	if record.Group == "default" && !supervisorroot.IsPrivateConfig(root, record.Binding.Supervisor.ConfigPath) {
		return fmt.Errorf("%w: default inspection group requires the store's private supervisor config", task.ErrEvidenceFault)
	}
	return nil
}

func New(request taskspec.TaskRecord, binding contract.Binding, group, operationID string) (contract.RequestRecord, error) {
	taskBytes, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		return contract.RequestRecord{}, err
	}
	record := contract.RequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        request.RootID,
		TaskID:        request.TaskID,
		Task:          contract.CloneTaskRecord(request),
		TaskSHA256:    taskdigest.ComputeSHA256(taskBytes),
		Binding:       binding,
		Group:         group,
		OperationID:   operationID,
	}
	record.Label = contract.LabelForIdentity(request.RootID, record.IdentityID())
	return record, nil
}

func ValidateFresh(rootID string, request *taskspec.TaskRecord) error {
	if request == nil {
		return errors.New("nil inspection task request")
	}
	if request.RootID != rootID {
		return taskfault.ErrIdentityMismatch
	}
	normalized := contract.CloneTaskRecord(*request)
	if err := taskspec.NormalizeRequestedConfig(&normalized); err != nil {
		return err
	}
	if !reflect.DeepEqual(normalized, *request) {
		return task.ErrRequestConflict
	}
	return taskspec.ValidateTaskRecord(request)
}

func Same(left, right contract.RequestRecord) bool {
	return left.SchemaVersion == right.SchemaVersion &&
		left.RootID == right.RootID &&
		left.TaskID == right.TaskID &&
		left.OperationID == right.OperationID &&
		left.TaskSHA256 == right.TaskSHA256 &&
		reflect.DeepEqual(left.Task, right.Task) &&
		reflect.DeepEqual(left.Binding, right.Binding) &&
		left.Group == right.Group &&
		left.Label == right.Label
}
