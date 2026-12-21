package resource

import (
	"context"
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	capturepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/captureindex"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitbinding"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"
)

// RecordCaptureCandidate publishes the immutable Git candidate before the
// coordinator creates its expected-absent tree ref.
func (r *Resource) RecordCaptureCandidate(ctx context.Context, candidate capturecontract.CaptureCandidate) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := capturepolicy.ValidateCandidate(candidate, r.request.WorkspaceID, candidate.OperationID); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		source, err := readRequiredSourceTx(tx)
		if err != nil {
			return err
		}
		if err = gitbinding.MatchBase(candidate.BaseOID, candidate.ObjectFormat, source); err != nil {
			return tx.Refuse(err)
		}
		if _, err := tx.Put(captureindex.CandidateName(candidate.OperationID), candidate); err != nil {
			return err
		}
		return tx.Verify(captureindex.CandidateName(candidate.OperationID), candidate)
	})
}

// CaptureCandidate reads one exact operation-bound candidate.
func (r *Resource) CaptureCandidate(ctx context.Context, operationID string) (capturecontract.CaptureCandidate, error) {
	if err := recordid.ValidateTaskID(operationID); err != nil {
		return capturecontract.CaptureCandidate{}, err
	}
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (capturecontract.CaptureCandidate, error) {
		var candidate capturecontract.CaptureCandidate
		var err error
		candidate, err = readCaptureCandidateTx(tx, r.request.WorkspaceID, operationID)
		if err != nil {
			return candidate, err
		}
		source, err := readRequiredSourceTx(tx)
		if err != nil {
			return candidate, err
		}
		return candidate, wrecord.Refuse(tx, gitbinding.MatchBase(candidate.BaseOID, candidate.ObjectFormat, source))
	})
}

// RecordCaptureReceipt stores root-proven capture evidence. It never changes
// a candidate or a provider outcome and never starts a helper.
func (r *Resource) RecordCaptureReceipt(ctx context.Context, receipt capturecontract.CaptureReceipt) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := capturepolicy.ValidateReceipt(receipt, r.request.WorkspaceID); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if receipt.Candidate != nil {
			matched, err := matchReceiptCandidateTx(tx, r.request.WorkspaceID, receipt)
			if err != nil {
				return err
			}
			if !matched {
				return tx.Refuse(taskfault.ErrIdentityMismatch)
			}
		}
		if _, err := tx.Put(captureindex.ReceiptName(receipt.OperationID), receipt); err != nil {
			return err
		}
		return tx.Verify(captureindex.ReceiptName(receipt.OperationID), receipt)
	})
}

// matchReceiptCandidateTx proves a claimed candidate and its source. The caller
// distinguishes an inconsistent stored receipt from a mismatched proposal.
func matchReceiptCandidateTx(tx *taskdir.ControlTransaction, workspaceID string, receipt capturecontract.CaptureReceipt) (bool, error) {
	candidate, err := readCaptureCandidateTx(tx, workspaceID, receipt.OperationID)
	if err != nil {
		return false, wrecord.Require(tx, err)
	}
	if !candidate.Equal(*receipt.Candidate) {
		return false, nil
	}
	source, err := readRequiredSourceTx(tx)
	if err != nil {
		return false, err
	}
	if err = wrecord.Refuse(tx, gitbinding.MatchBase(candidate.BaseOID, candidate.ObjectFormat, source)); err != nil {
		return false, err
	}
	return true, nil
}

// CaptureReceipt reads one exact root-proven capture receipt and validates its
// optional candidate echo against the immutable candidate record.
func (r *Resource) CaptureReceipt(ctx context.Context, operationID string) (capturecontract.CaptureReceipt, error) {
	if err := recordid.ValidateTaskID(operationID); err != nil {
		return capturecontract.CaptureReceipt{}, err
	}
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (capturecontract.CaptureReceipt, error) {
		return readCaptureReceiptTx(tx, r.request.WorkspaceID, operationID)
	})
}

// CaptureIDs enumerates and validates every capture candidate and receipt;
// filename parsing only identifies which exact records must be decoded.
func (r *Resource) CaptureIDs(ctx context.Context) ([]string, error) {
	ids, err := wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) ([]string, error) {
		candidates, receipts, err := r.readCaptureIndex(tx)
		if err != nil {
			return nil, err
		}
		if err = validateCaptureIndexSource(tx, candidates); err != nil {
			return nil, err
		}
		return captureindex.IDs(candidates, receipts), nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return ids, nil
}

func (r *Resource) readCaptureIndex(tx *taskdir.ControlTransaction) (candidates map[string]capturecontract.CaptureCandidate, receipts map[string]bool, resultErr error) {
	names, err := tx.RecordNames()
	if err != nil {
		return nil, nil, err
	}
	candidates = make(map[string]capturecontract.CaptureCandidate)
	receipts = make(map[string]bool)
	for _, name := range names {
		id, kind, parseErr := captureindex.Parse(name)
		if parseErr != nil {
			return nil, nil, tx.Refuse(parseErr)
		}
		switch kind {
		case captureindex.Unrelated:
			continue
		case captureindex.Candidate:
			candidate, readErr := readCaptureCandidateTx(tx, r.request.WorkspaceID, id)
			if readErr != nil {
				return nil, nil, wrecord.Require(tx, readErr)
			}
			candidates[id] = candidate
		case captureindex.Receipt:
			if _, err = readCaptureReceiptTx(tx, r.request.WorkspaceID, id); err != nil {
				return nil, nil, wrecord.Require(tx, err)
			}
			receipts[id] = true
		}
	}
	return candidates, receipts, nil
}

func validateCaptureIndexSource(tx *taskdir.ControlTransaction, candidates map[string]capturecontract.CaptureCandidate) error {
	if len(candidates) == 0 {
		return nil
	}
	source, err := readRequiredSourceTx(tx)
	if err != nil {
		return err
	}
	if err := captureindex.MatchSource(candidates, source); err != nil {
		return tx.Refuse(err)
	}
	return nil
}

func readCaptureCandidateTx(tx *taskdir.ControlTransaction, workspaceID, operationID string) (capturecontract.CaptureCandidate, error) {
	if recordid.ValidateTaskID(operationID) != nil {
		return capturecontract.CaptureCandidate{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	var candidate capturecontract.CaptureCandidate
	if err := tx.Read(captureindex.CandidateName(operationID), &candidate); err != nil {
		return capturecontract.CaptureCandidate{}, wrecord.ClassifyRead(err)
	}
	if err := capturepolicy.ValidateCandidate(candidate, workspaceID, operationID); err != nil {
		return capturecontract.CaptureCandidate{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(captureindex.CandidateName(operationID), candidate); err != nil {
		return capturecontract.CaptureCandidate{}, err
	}
	return candidate, nil
}

func readCaptureReceiptTx(tx *taskdir.ControlTransaction, workspaceID, operationID string) (capturecontract.CaptureReceipt, error) {
	if recordid.ValidateTaskID(operationID) != nil {
		return capturecontract.CaptureReceipt{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	var receipt capturecontract.CaptureReceipt
	if err := tx.Read(captureindex.ReceiptName(operationID), &receipt); err != nil {
		return capturecontract.CaptureReceipt{}, wrecord.ClassifyRead(err)
	}
	if err := capturepolicy.ValidateReceipt(receipt, workspaceID); err != nil {
		return capturecontract.CaptureReceipt{}, wrecord.Refuse(tx, err)
	}
	if err := operationproof.Match(operationID, receipt.OperationID); err != nil {
		return capturecontract.CaptureReceipt{}, tx.Refuse(err)
	}
	if err := tx.Verify(captureindex.ReceiptName(operationID), receipt); err != nil {
		return capturecontract.CaptureReceipt{}, err
	}
	if receipt.Candidate != nil {
		matched, err := matchReceiptCandidateTx(tx, workspaceID, receipt)
		if err != nil {
			return capturecontract.CaptureReceipt{}, err
		}
		if !matched {
			return capturecontract.CaptureReceipt{}, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
		}
	}
	return receipt, nil
}
