// Package capture validates candidate and receipt evidence including historical closure shapes.
package capture

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	closurecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/closure"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

func ValidateCandidate(candidate capturecontract.CaptureCandidate, workspaceID, operationID string) error {
	if candidate.SchemaVersion != task.SchemaVersion || candidate.WorkspaceID != workspaceID || candidate.OperationID != operationID {
		return taskfault.ErrIdentityMismatch
	}
	if err := errors.Join(recordid.ValidateTaskID(candidate.WorkspaceID), recordid.ValidateTaskID(candidate.OperationID), usecontract.ValidateSubject(candidate.Subject)); err != nil {
		return err
	}
	if err := gitobject.ValidateObjectFormat(candidate.ObjectFormat); err != nil {
		return err
	}
	for _, oid := range []string{candidate.BaseOID, candidate.ObservedHEAD, candidate.TreeOID} {
		if err := gitobject.ValidateOID(oid, candidate.ObjectFormat); err != nil {
			return err
		}
	}
	if candidate.IndexSHA256 != "" {
		if err := taskdigest.ValidateSHA256(candidate.IndexSHA256); err != nil {
			return err
		}
	}
	if candidate.Turn != nil {
		if candidate.Subject.Kind != usecontract.SubjectTask {
			return taskfault.ErrIdentityMismatch
		}
		if err := capturecontract.ValidateTurnObservation(*candidate.Turn, candidate.ObjectFormat); err != nil {
			return err
		}
	}
	return ownedrefcontract.ValidateOwnedRef(candidate.SnapshotRef)
}

func ValidateReceipt(receipt capturecontract.CaptureReceipt, workspaceID string) error {
	if receipt.SchemaVersion != task.SchemaVersion || receipt.WorkspaceID != workspaceID {
		return taskfault.ErrIdentityMismatch
	}
	if err := errors.Join(recordid.ValidateTaskID(receipt.WorkspaceID), recordid.ValidateTaskID(receipt.OperationID), usecontract.ValidateSubject(receipt.Subject), validateCaptureClosure(receipt)); err != nil {
		return err
	}
	switch receipt.Status {
	case "captured":
		if receipt.Candidate == nil {
			return taskfault.ErrIdentityMismatch
		}
	case "unavailable":
	default:
		return taskfault.ErrIdentityMismatch
	}
	if receipt.Candidate != nil {
		if err := ValidateCandidate(*receipt.Candidate, workspaceID, receipt.OperationID); err != nil {
			return err
		}
		if receipt.Candidate.Subject != receipt.Subject {
			return taskfault.ErrIdentityMismatch
		}
	}
	for _, artifact := range receipt.Artifacts {
		if err := artifactcontract.ValidateArtifact(artifact); err != nil {
			return err
		}
		if artifact.Truncated {
			return taskfault.ErrIdentityMismatch
		}
	}
	if receipt.Candidate != nil {
		return capturecontract.ValidateTurnArtifacts(*receipt.Candidate, receipt.Artifacts)
	}
	return nil
}

// validateCaptureClosure applies the canonical closure rule. A capture whose
// worker never ran keeps its historical order: the unavailable disposition is
// checked before the closure digests. ValidateClosureEvidence reports a worker
// that never ran for every unlaunched or unregistered shape, including one
// whose digests it refuses; an unknown or open kind is refused first, and any
// other refused shape yields the same identity mismatch either way.
// TestCaptureClosureKeepsHistoricalErrorOrder pins this classification.
func validateCaptureClosure(receipt capturecontract.CaptureReceipt) error {
	closure := closurecontract.ClosureEvidence{
		Kind: receipt.LifetimeClosure, TerminationSHA256: receipt.TerminationSHA256,
		WorkerWaitSHA256: receipt.WorkerWaitSHA256, UnlaunchedSHA256: receipt.UnlaunchedSHA256,
	}
	workerMayHaveRun, err := closurecontract.ValidateClosureEvidence(closure)
	if errors.Is(err, taskfault.ErrInvalidEnum) {
		return err
	}
	if !workerMayHaveRun {
		if statusErr := validateUnavailableCaptureClosure(receipt, "capture_not_launched"); statusErr != nil {
			return statusErr
		}
	}
	return err
}

func validateUnavailableCaptureClosure(receipt capturecontract.CaptureReceipt, reason string) error {
	if receipt.Status != "unavailable" || receipt.ReasonCode != reason || receipt.Candidate != nil || len(receipt.Artifacts) != 0 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
