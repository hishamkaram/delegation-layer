package admission

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wsrecovery "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/recovery"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	wsoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// AdmissionFinish separates the original finalization stages for presentation.
// It carries observations and errors, never a lease or mutable resource owner.
type AdmissionFinish struct {
	Description      wsdescription.Description
	OperationID      string
	AbortError       error
	DescriptionError error
	CloseError       error
}

// Finish retains the use owner through admission recovery and observation,
// then releases it once. The caller presents errors in their original phases.
func (m *Admission) Finish(store *taskdir.Store, cause error, taskCreated bool, recoverInspection wssubmission.InspectionRecovery) AdmissionFinish {
	return m.FinishContext(context.Background(), store, cause, taskCreated, recoverInspection)
}

// FinishContext uses the existing independent cleanup budget and retains
// caller context values. It never renews a helper deadline.
func (m *Admission) FinishContext(parent context.Context, store *taskdir.Store, cause error, taskCreated bool, recoverInspection wssubmission.InspectionRecovery) AdmissionFinish {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), workspace.DefaultBudget)
	defer cancel()
	finished := AdmissionFinish{OperationID: m.operationID}
	if retained := m.retainLifetimeCleanup(store, cause); retained != nil {
		finished.CloseError = retained
		if m.resource != nil {
			finished.Description, finished.DescriptionError = wsdescription.Describe(ctx, m.resource)
			if m.operationID != "" {
				finished.Description.OperationID = m.operationID
			}
			if descriptionCleanup := m.retainLifetimeCleanup(store, finished.DescriptionError); descriptionCleanup != nil {
				finished.CloseError = errors.Join(finished.CloseError, descriptionCleanup)
			}
		}
		return finished
	}
	if m.resource == nil {
		finished.CloseError = m.Close()
		return finished
	}
	if cause != nil && !m.existing && m.reservation.Sequence != 0 && !taskCreated {
		abortErr := wsrecovery.ReconcileUnlaunchedAdmission(ctx, store, m.resource, m.reservation, recoverInspection)
		if retained := m.retainLifetimeCleanup(store, abortErr); retained != nil {
			finished.AbortError, finished.CloseError = abortErr, retained
			return finished
		}
		if abortErr != nil && (!errors.Is(abortErr, workspace.ErrPending) || !wspending.PendingError(abortErr)) {
			finished.AbortError = abortErr
			cause = errors.Join(cause, abortErr)
		}
	}
	finished.Description, finished.DescriptionError, finished.CloseError = m.describeFinish(ctx, store, cause)
	if finished.CloseError == nil {
		finished.CloseError = m.Close()
	}
	return finished
}

func (m *Admission) describeFinish(ctx context.Context, store *taskdir.Store, cause error) (wsdescription.Description, error, error) {
	description, err := wsdescription.Describe(ctx, m.resource)
	if retained := m.retainLifetimeCleanup(store, err); retained != nil {
		return description, err, retained
	}
	if m.operationID == "" {
		return description, err, nil
	}
	description.OperationID = m.operationID
	operationErr := wsoutcome.DescribeOperation(ctx, store, m.resource, m.operationID, &description)
	if retained := m.retainLifetimeCleanup(store, operationErr); retained != nil {
		return description, errors.Join(err, operationErr), retained
	}
	if operationErr != nil && (!errors.Is(operationErr, workspace.ErrPending) || !wspending.PendingError(operationErr)) && cause == nil {
		err = errors.Join(err, operationErr)
	}
	return description, err, nil
}
