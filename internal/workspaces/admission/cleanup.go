// Package admission owns dispatch preparation and the release of every retained workspace use owner.
package admission

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

// AdmissionCleanupError retains the exact admission whose inner use-owner,
// resource could not close. The caller keeps its borrowed Store open until
// Admission().Close succeeds.
// This handle grants cleanup ownership, never another admission or launch.
type AdmissionCleanupError struct {
	admission *Admission
	cause     error
}

func (*AdmissionCleanupError) WorkspaceAdmissionCleanup() {}

func (e *AdmissionCleanupError) AsCleanup(target any) bool {
	if marker, ok := target.(*wspending.AdmissionCleanup); ok {
		*marker = e
		return true
	}
	dst, ok := target.(**AdmissionCleanupError)
	if ok {
		*dst = e
	}
	return ok
}

func (e *AdmissionCleanupError) Error() string {
	return "workspace admission cleanup unresolved: " + e.cause.Error()
}

func (e *AdmissionCleanupError) Unwrap() error         { return e.cause }
func (e *AdmissionCleanupError) Admission() *Admission { return e.admission }

// CleanupPending describes unresolved ownership, never admission permission.
func (m *Admission) CleanupPending() bool {
	if m == nil {
		return false
	}
	if m.storeCleanupPending() {
		return true
	}
	for _, child := range m.childOwners {
		if child.CleanupPending() {
			return true
		}
	}
	return m.owner.CleanupPending() || m.resource != nil
}

// Admission owns the retained references; each exact lease remains the owner
// of its native pending state. Only explicit Close mutates those resources.
func (m *Admission) retainLifetimeCleanup(store *taskdir.Store, cause error) error {
	retained := false
	prooferr.AnyErrorNode(cause, func(node error) bool {
		var child interface{ RetainedStore() *taskdir.Store }
		if errors.As(node, &child) && child != nil && child.RetainedStore() == store {
			retained = true
			m.storeCleanup = errors.Join(m.storeCleanup, node)
		}
		var cleanup *taskdir.LifetimeOwnerCleanupError
		if errors.As(node, &cleanup) && cleanup.Lease().RetainsStore(store) {
			retained = true
			child := cleanup.Lease()
			if child != m.owner && !slices.Contains(m.childOwners, child) {
				m.childOwners = append(m.childOwners, child)
			}
		}
		return false
	})
	if !retained {
		return nil
	}
	return &AdmissionCleanupError{admission: m, cause: cause}
}

func (m *Admission) storeCleanupPending() bool {
	return m != nil && prooferr.AnyErrorNode(m.storeCleanup, func(node error) bool {
		var child interface{ RetainedStore() *taskdir.Store }
		return errors.As(node, &child) && child != nil && child.RetainedStore() != nil
	})
}

func (m *Admission) closeAfter(store *taskdir.Store, cause error) error {
	if retained := m.retainLifetimeCleanup(store, cause); retained != nil {
		return retained
	}
	return m.Close()
}
