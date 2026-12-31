package contract

import (
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func CurrentVersionForMode(mode string) string {
	if mode == ModeReadOnly {
		return CurrentReadOnlyVersion
	}
	return CurrentWorkspaceVersion
}

// PreOutcomeVersionForMode is the last fresh-default revision of mode before v9
// read Pi's native outcome fields.
func PreOutcomeVersionForMode(mode string) string {
	if mode == ModeReadOnly {
		return PriorReadOnlyVersion
	}
	return PriorWorkspaceVersion
}

func PreOutcomeReferenceForMode(mode string) predicateref.PredicateRef {
	return ReferenceForVersion(mode, PreOutcomeVersionForMode(mode))
}

// SharesCurrentLaunch reports whether tasks recorded under reference launch
// like fresh tasks of mode, so a successor can use the current evidence policy
// of its own transport.
func SharesCurrentLaunch(mode string, reference predicateref.PredicateRef) bool {
	return reference.Equal(ReferenceForMode(mode)) ||
		reference.Equal(InteractiveReference(mode)) ||
		reference.Equal(ReferenceForVersion(mode, OutcomeEvidenceVersion)) ||
		reference.Equal(PreOutcomeReferenceForMode(mode))
}

func RecoverableReferencesForMode(mode string) []predicateref.PredicateRef {
	if mode == ModeReadOnly {
		return []predicateref.PredicateRef{ReadOnlyV9Reference(), ReadOnlyV6Reference(), ReadOnlyV5Reference()}
	}
	return []predicateref.PredicateRef{WorkspaceWriteV9Reference(), WorkspaceWriteV8Reference(), WorkspaceWriteV7Reference()}
}
