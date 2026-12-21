// Package admissioncleanup tracks retained stores and lifetime or workspace cleanup.
package admissioncleanup

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
)

// Unresolved reports active cleanup owners in this invocation's causal
// graph. It confers no actuation or retry permission and differs from the
// historical presence of a cleanup fault whose owner has already settled.
func Unresolved(cause error) bool {
	return Pending(cause) || taskdir.CleanupHasRetainedStore(cause)
}

// CloseStore retains the store if cleanup owns it or close failed.
func CloseStore(store *taskdir.Store, cause error) (*taskdir.Store, error) {
	if Pending(cause) || taskdir.CleanupRetainsStore(cause, store) {
		return store, nil
	}
	if err := store.Close(); err != nil {
		return store, err
	}
	return nil, nil
}

// Pending reports active lifetime or workspace cleanup, independently of retained stores.
func Pending(cause error) bool {
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		var lifetime *taskdir.LifetimeOwnerCleanupError
		if errors.As(node, &lifetime) && lifetime.Lease().CleanupPending() {
			return true
		}
		var admission *workspaceadmission.AdmissionCleanupError
		if errors.As(node, &admission) && admission != nil && admission.Admission().CleanupPending() {
			return true
		}
		return false
	})
}

// Fault also recognizes settled cleanup failures that bar retry.
func Fault(cause error) bool {
	return taskdir.CleanupFault(cause) || prooferr.AnyErrorNode(cause, func(node error) bool {
		var admission *workspaceadmission.AdmissionCleanupError
		return errors.As(node, &admission)
	})
}
