package operation

import (
	"context"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/receiptread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/permit"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// StopPermit represents a durable one-use stop intent for an already observed
// exact target. Its identity, target, and supervisor binding are copied from
// the saved operation at claim time; it cannot grant a new submission or
// native start.
type StopPermit struct {
	state         *permit.OneShot
	rootID        string
	taskID        string
	queueGroup    string
	numericTaskID int64
	supervisor    supervisorref.SupervisorRef
}

// ConsumeInspectionStop marks the stop permit consumed before an external
// supervisor mutation. Its name is action-specific so this permit cannot
// satisfy pueue's group or submission interface.
func (p *StopPermit) ConsumeInspectionStop() error {
	if p == nil {
		return task.ErrInvalidPermit
	}
	return p.state.Use()
}

// InspectionStopRootID returns the root identity saved in the operation.
func (p *StopPermit) InspectionStopRootID() string {
	if p == nil {
		return ""
	}
	return p.rootID
}

// InspectionStopTaskID returns the task identity saved in the operation.
func (p *StopPermit) InspectionStopTaskID() string {
	if p == nil {
		return ""
	}
	return p.taskID
}

// InspectionQueueGroup returns the queue group saved in the operation.
func (p *StopPermit) InspectionQueueGroup() string {
	if p == nil {
		return ""
	}
	return p.queueGroup
}

// InspectionStopNumericTaskID returns a defensive copy of the saved numeric
// target so callers cannot mutate permit state after validation.
func (p *StopPermit) InspectionStopNumericTaskID() *int64 {
	if p == nil {
		return nil
	}
	id := p.numericTaskID
	return &id
}

// InspectionStopSupervisor returns the supervisor binding saved in the
// operation. The value is returned by copy.
func (p *StopPermit) InspectionStopSupervisor() supervisorref.SupervisorRef {
	if p == nil {
		return supervisorref.SupervisorRef{}
	}
	return p.supervisor
}

// Consume retains the journal-level one-shot API for callers that consume a
// stop permit directly. The pueue boundary uses the action-specific method.
func (p *StopPermit) Consume() error {
	return p.ConsumeInspectionStop()
}

// ClaimStop performs no external operation and is safe under the budget owner's
// completion arbitration. Target discovery must have finished before entry.
func (o *Operation) ClaimStop(deadline time.Time) (*StopPermit, contract.StopRequestRecord, error) {
	if o == nil || o.control == nil || !deadline.Equal(o.deadline) {
		return nil, contract.StopRequestRecord{}, task.ErrEvidenceFault
	}
	var record contract.StopRequestRecord
	var created bool
	// The stop request names the receipt's target, so the receipt is proven
	// in the transaction that writes the request.
	err := o.writeOverReceipt(context.Background(), func(tx *taskdir.ControlTransaction, receipt contract.ReceiptRecord) error {
		record = contract.StopRequestRecord{
			SchemaVersion: task.SchemaVersion, RequestSHA256: o.digest, NumericTaskID: *receipt.NumericTaskID,
			Supervisor: o.request.Binding.Supervisor, Deadline: o.request.Deadline,
		}
		var putErr error
		created, putErr = tx.Put(recordname.StopRequest, record)
		return putErr
	})
	// A closed operation cannot supply stop authority. A lock, receipt or
	// cleanup failure keeps its own cause, even when it also reports closure.
	if taskdir.ControlDirClosed(err) {
		return nil, contract.StopRequestRecord{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if err != nil {
		return nil, contract.StopRequestRecord{}, err
	}
	if !created {
		return nil, record, contract.ErrStopAlreadyClaimed
	}
	return &StopPermit{
		state:         new(permit.OneShot),
		rootID:        o.request.RootID,
		taskID:        o.request.IdentityID(),
		queueGroup:    o.request.Group,
		numericTaskID: record.NumericTaskID,
		supervisor:    o.request.Binding.Supervisor,
	}, record, nil
}

var _ pueue.InspectionStopPermit = (*StopPermit)(nil)

// recordStopEvidence writes one record derived from the saved stop request:
// the transaction reads the request and its receipt, proves both and then
// writes what derive builds from the request and its digest.
func (o *Operation) recordStopEvidence(ctx context.Context, name string, derive func(contract.StopRequestRecord, string) (any, error)) error {
	if o == nil || o.control == nil {
		return os.ErrClosed
	}
	return o.write(ctx, func(tx *taskdir.ControlTransaction) error {
		var request contract.StopRequestRecord
		if err := tx.Read(recordname.StopRequest, &request); err != nil {
			return err
		}
		receipt, err := receiptread.Read(tx, o.digest)
		if err != nil {
			return err
		}
		if request.SchemaVersion != task.SchemaVersion || request.RequestSHA256 != o.digest || request.Supervisor != o.request.Binding.Supervisor || request.Deadline != o.request.Deadline || request.NumericTaskID != *receipt.NumericTaskID {
			return tx.Refuse(task.ErrEvidenceFault)
		}
		data, err := controlrecord.MarshalCanonical(request)
		if err != nil {
			return tx.Refuse(task.ErrEvidenceFault)
		}
		// derive decides only from the read request: its refusal waits for
		// that request's proof.
		record, err := derive(request, taskdigest.ComputeSHA256(data))
		if err != nil {
			return tx.Refuse(err)
		}
		_, err = tx.Put(name, record)
		return err
	})
}

// RecordStopReply records an acknowledgment only. It never supplies termination
// evidence. An uncertain reply remains absent rather than defaulting to false.
func (o *Operation) RecordStopReply(id int64, action string, acknowledged bool) error {
	return o.RecordStopReplyContext(context.Background(), id, action, acknowledged)
}

// RecordStopReplyContext records an acknowledgment while honoring the caller's
// lifetime for both the bound request read and the durable write.
func (o *Operation) RecordStopReplyContext(ctx context.Context, id int64, action string, acknowledged bool) error {
	return o.recordStopEvidence(ctx, recordname.StopReply, func(request contract.StopRequestRecord, digest string) (any, error) {
		if request.NumericTaskID != id || (action != "remove" && action != "kill" && action != "terminate") {
			return nil, task.ErrEvidenceFault
		}
		return contract.StopReplyRecord{
			SchemaVersion: task.SchemaVersion, StopSHA256: digest, NumericTaskID: id, Action: action, Acknowledged: acknowledged,
		}, nil
	})
}

// RecordStopObservation is called only after separate supervisor reconciliation
// observes the exact target ended. A stop acknowledgment cannot call this path.
func (o *Operation) RecordStopObservation(id int64) error {
	return o.RecordStopObservationContext(context.Background(), id)
}

// RecordStopObservationContext records an independently observed termination
// while honoring the caller's lifetime for both the bound request read and the
// durable write.
func (o *Operation) RecordStopObservationContext(ctx context.Context, id int64) error {
	return o.recordStopEvidence(ctx, recordname.StopObservation, func(request contract.StopRequestRecord, digest string) (any, error) {
		if request.NumericTaskID != id {
			return nil, task.ErrEvidenceFault
		}
		return contract.StopObservationRecord{
			SchemaVersion: task.SchemaVersion, StopSHA256: digest, NumericTaskID: id, State: "ended",
		}, nil
	})
}
