package taskdir

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// MatchStoreCleanup exposes the exact cleanup pointer and the borrowed
// Store view used by custody checks. Never search the owner's original cause,
// which may include a verdict withheld by prooferr.JoinOutcome.
func MatchStoreCleanup[T interface{ RetainedStore() *Store }](owner T, target any) bool {
	switch dst := target.(type) {
	case *T:
		*dst = owner
	case *interface{ RetainedStore() *Store }:
		*dst = owner
	default:
		return false
	}
	return true
}

func (e *NamespaceCleanupError) AsCleanup(target any) bool {
	return MatchStoreCleanup(e, target)
}

func (e *ConnectorTaskCleanupError) AsCleanup(target any) bool {
	return MatchStoreCleanup(e, target)
}

func (e *ConnectorMaintenanceCleanupError) AsCleanup(target any) bool {
	return MatchStoreCleanup(e, target)
}

func (e *ControlObservationCleanupError) AsCleanup(target any) bool {
	return MatchStoreCleanup(e, target)
}

func (e *RemoteByteCleanupError) AsCleanup(target any) bool {
	return MatchStoreCleanup(e, target)
}

func (e *RemoteUseCleanupError) AsCleanup(target any) bool {
	return MatchStoreCleanup(e, target)
}

func (e *LifetimeOwnerCleanupError) AsCleanup(target any) bool {
	dst, ok := target.(**LifetimeOwnerCleanupError)
	if ok {
		*dst = e
	}
	return ok
}

// CleanupRetainsStore observes cleanup ownership throughout the whole error
// graph. RetainedStore names a borrowed Store still needed by a caller-owned
// cleanup handle; it grants no retry, lifecycle or mutation authority.
func CleanupRetainsStore(cause error, store *Store) bool {
	if store == nil {
		return false
	}
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		var retained interface{ RetainedStore() *Store }
		if errors.As(node, &retained) && retained != nil && retained.RetainedStore() == store {
			return true
		}
		var lifetime *LifetimeOwnerCleanupError
		return errors.As(node, &lifetime) && lifetime != nil && lifetime.Lease().RetainsStore(store)
	})
}

// CleanupHasRetainedStore reports an active dependent cleanup in this
// invocation's error graph. Its ancestor lease must stay held even when the
// child borrowed another Store for the same root. This is dependency custody;
// CleanupRetainsStore separately decides exact Store handle custody.
func CleanupHasRetainedStore(cause error) bool {
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		var retained interface{ RetainedStore() *Store }
		if errors.As(node, &retained) && retained != nil && retained.RetainedStore() != nil {
			return true
		}
		var lifetime *LifetimeOwnerCleanupError
		return errors.As(node, &lifetime) && lifetime != nil && lifetime.Lease().CleanupPending()
	})
}

// CleanupFault reports a typed storage cleanup failure, including historical
// errors whose resource owner has since settled. It grants no custody or retry.
func CleanupFault(cause error) bool {
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		var retained interface{ RetainedStore() *Store }
		var lifetime *LifetimeOwnerCleanupError
		return errors.As(node, &retained) || errors.As(node, &lifetime)
	})
}
