// Package failure selects the persisted reason for a failed workspace operation.
package failure

import (
	"context"
	"errors"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
)

// Reason classifies a worker failure before diagnostic publication.
func Reason(kind string, err error) string {
	// Forget has its own closed reason set; identity and executable faults
	// are generic forget failures there.
	if kind == workspace.OperationForget {
		return forgetFailureReason(err)
	}
	if errors.Is(err, workspace.ErrIdentity) || errors.Is(err, gitrepocontract.ErrIdentityMismatch) || prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
		return "workspace_identity_changed"
	}
	if errors.Is(err, exec.ErrNotFound) {
		if kind == workspace.OperationVerify {
			return "verification_command_unavailable"
		}
		return "git_executable_unavailable"
	}
	switch kind {
	case workspace.OperationProvision:
		var refused *config.UnreachableError
		if errors.As(err, &refused) && prooferr.Explains(refused, err) {
			return wsresult.SourceCwdUnavailableReason
		}
		return "workspace_provision_failed"
	case workspace.OperationCapture:
		return "workspace_capture_failed"
	case workspace.OperationVerify:
		return "workspace_verification_failed"
	case workspace.OperationRemove:
		return "workspace_removal_failed"
	case workspace.OperationCheckpoint:
		return "checkpoint_failed"
	case workspace.OperationCheckpointRemove:
		return "checkpoint_removal_failed"
	default:
		return "workspace_operation_failed"
	}
}

// forgetFailureReason names the two Git refusals whose recovery differs. A
// hidden owned ref needs the operator to inspect it; a Git proven to accept a
// dangling symbolic ref needs another Git. Every other forget failure,
// including an identity or executable fault and a joined cancellation or
// deadline, which contest the verdict, keeps the generic reason.
func forgetFailureReason(err error) string {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || forgetVerdictContested(err) {
		return wsresult.ForgetFailedReason
	}
	switch {
	case errors.Is(err, ownedrefcontract.ErrHiddenOwnedRef):
		return wsresult.RefHiddenReason
	case errors.Is(err, ownedrefcontract.ErrGitAcceptsDanglingRef):
		return wsresult.RefAbsenceUnprovableReason
	default:
		return wsresult.ForgetFailedReason
	}
}

// forgetVerdictContested reports an identity or executable fault: a Git
// verdict beside it may describe another repository or Git.
func forgetVerdictContested(err error) bool {
	return errors.Is(err, workspace.ErrIdentity) || errors.Is(err, gitrepocontract.ErrIdentityMismatch) ||
		prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) || errors.Is(err, exec.ErrNotFound)
}
