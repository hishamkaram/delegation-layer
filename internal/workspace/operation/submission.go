package operation

import (
	"context"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
)

// submissionGuardName is the create-once guard of the supervisor submission.
const submissionGuardName = "submission.json"

type operationGuard struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
}

// Claim records a create-once side-effect guard under the operation lock.
func (o *Operation) Claim(ctx context.Context, name string) (bool, error) {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return false, err
	}
	return taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return o.WithLifetimeLaunchPermissionContext(ctx, fn)
	}, func(tx *taskdir.ControlTransaction) (bool, error) {
		return tx.Put(name, operationGuard{SchemaVersion: task.SchemaVersion, RequestSHA256: o.digest})
	})
}

// SubmissionPermit is consumed exactly once by the existing scheduling edge.
type SubmissionPermit struct {
	mu        sync.Mutex
	operation *Operation
	consumed  bool
}

// SubmissionPermit claims the create-once submission guard. An earlier claim
// is task.ErrAlreadySubmitted and yields no permit.
func (o *Operation) SubmissionPermit(ctx context.Context) (*SubmissionPermit, error) {
	created, err := o.Claim(ctx, submissionGuardName)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, task.ErrAlreadySubmitted
	}
	return &SubmissionPermit{operation: o}, nil
}

// SubmissionClaimed reports whether the create-once submission guard is
// claimed. A present guard is validated and proven; a direct absence is
// false; a failed proof is uncertain durability and never a claim.
func (o *Operation) SubmissionClaimed(ctx context.Context) (bool, error) {
	return wrecord.ReadValue(ctx, o.control, o.reading, func(tx *taskdir.ControlTransaction) (bool, error) {
		var claimed bool
		var guard operationGuard
		if err := tx.Read(submissionGuardName, &guard); task.RecordAbsent(err) {
			return claimed, nil
		} else if err != nil {
			return claimed, err
		}
		if guard != (operationGuard{SchemaVersion: task.SchemaVersion, RequestSHA256: o.digest}) {
			return claimed, tx.Refuse(task.ErrEvidenceFault)
		}
		claimed = true
		return claimed, nil
	})
}

func (p *SubmissionPermit) ConsumeInspectionSubmission() error {
	if p == nil || p.operation == nil {
		return task.ErrInvalidPermit
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.consumed {
		return task.ErrInvalidPermit
	}
	p.consumed = true
	return nil
}

func (p *SubmissionPermit) InspectionSubmissionRootID() string {
	if p == nil || p.operation == nil {
		return ""
	}
	return p.operation.request.RootID
}

func (p *SubmissionPermit) InspectionSubmissionTaskID() string {
	if p == nil || p.operation == nil {
		return ""
	}
	return p.operation.request.OperationID
}

func (p *SubmissionPermit) InspectionQueueGroup() string { return "default" }

func (p *SubmissionPermit) InspectionSubmissionSupervisor() supervisorref.SupervisorRef {
	if p == nil || p.operation == nil {
		return supervisorref.SupervisorRef{}
	}
	return p.operation.request.Supervisor
}
