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

func PriorVersionForMode(mode string) string {
	if mode == ModeReadOnly {
		return PriorReadOnlyVersion
	}
	return PriorWorkspaceVersion
}

func PriorReferenceForMode(mode string) predicateref.PredicateRef {
	return ReferenceForVersion(mode, PriorVersionForMode(mode))
}

func RecoverableReferencesForMode(mode string) []predicateref.PredicateRef {
	if mode == ModeReadOnly {
		return []predicateref.PredicateRef{ReadOnlyV6Reference(), ReadOnlyV5Reference()}
	}
	return []predicateref.PredicateRef{WorkspaceWriteV8Reference(), WorkspaceWriteV7Reference()}
}
