package launchset

import (
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
)

// Ledger is the one mutable ownership record for a
// cooperative scope. Registered roots authorize their current process group;
// retained references identify exact discovered processes and do not carry
// that group authority forward.
type Ledger struct {
	registered []launchidentity.LaunchRef
	retained   []launchidentity.LaunchRef
}

func (l *Ledger) Register(ref launchidentity.LaunchRef) {
	l.registered = AppendUnique(l.registered, ref)
}

func (l *Ledger) Roots(explicit []launchidentity.LaunchRef) []launchidentity.LaunchRef {
	if len(explicit) > 0 {
		roots := make([]launchidentity.LaunchRef, 0, len(explicit))
		for _, ref := range explicit {
			roots = AppendUnique(roots, ref)
		}
		return roots
	}
	return append([]launchidentity.LaunchRef(nil), l.registered...)
}

func (l *Ledger) RetainedRefs() []launchidentity.LaunchRef {
	return append([]launchidentity.LaunchRef(nil), l.retained...)
}

func (l *Ledger) ReplaceRetained(refs, roots []launchidentity.LaunchRef) {
	retained := make([]launchidentity.LaunchRef, 0, len(refs))
	for _, ref := range refs {
		if containsLaunchRefIdentity(roots, ref) || containsLaunchRefIdentity(retained, ref) {
			continue
		}
		retained = append(retained, ref)
	}
	l.retained = retained
}

func (l *Ledger) Merge(launchRefs []launchidentity.LaunchRef) []launchidentity.LaunchRef {
	roots := l.Roots(launchRefs)
	retained := l.RetainedRefs()
	refs := make([]launchidentity.LaunchRef, 0, len(roots)+len(retained))
	for _, ref := range roots {
		refs = AppendUnique(refs, ref)
	}
	for _, ref := range retained {
		refs = AppendUnique(refs, ref)
	}
	return refs
}
