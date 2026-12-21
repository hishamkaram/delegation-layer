// Package queueadmission reconciles a supervisor row for a runner or a
// repeated submission. Passive status performs its own read-only comparison.
package queueadmission

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptmatch"
)

// Reconcile proves the receipt of a matching row before using its identity
// or liveness. A failed recovery proof ends this attempt without a second read.
func Reconcile(td *taskdir.TaskDir, response *projected.Observation, observation queueobservation.Observation, reconcileErr error) (queueobservation.Observation, error) {
	var receiptErr error
	if observation.Matched && !errors.Is(reconcileErr, prooferr.ErrUncertainDurability) {
		receiptErr = receiptmatch.RequireDurableSupervisorReceipt(td, observation)
		reconcileErr = errors.Join(reconcileErr, receiptErr)
	}
	if errors.Is(reconcileErr, prooferr.ErrUncertainDurability) {
		return response.WithholdQueue(observation), reconcileErr
	}
	response.Supervisor = queueview.DescribeSupervisor(observation)
	response.LivenessObserved, response.AdmissionObserved = true, true
	response.Liveness = queueview.LivenessFromQueue(observation.State)
	response.Pending = projected.ObservedPending(observation)
	if observation.Matched && receiptErr == nil {
		response.Admission = task.AdmissionAdmitted
	} else {
		response.Admission = task.AdmissionUnknown
	}
	return observation, reconcileErr
}
