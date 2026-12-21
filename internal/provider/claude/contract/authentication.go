package contract

import (
	"strings"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const (
	authenticationPredicateVersion               = "native-permissions-v7"
	authenticationWorkspaceWritePredicateVersion = "native-permissions-v8"
)

const AuthenticationPolicy = "; structured authentication diagnosis: only a root assistant event after init with the exact session_id and an unambiguous top-level error string authentication_failed may correlate with the next root result whose terminal_reason is api_error; every root result consumes that correlation; only the reported failure of an otherwise valid identity-matched stream reports provider_authentication_failed, with no provider text; nested messages, arbitrary content, stderr, unknown or ambiguous error forms never imply authentication failure"

func authenticationNativeContract(mode string) string {
	contract := followUpNativeContract(mode)
	if contract == "" {
		return ""
	}
	old, next := predicateVersion, authenticationPredicateVersion
	if mode == WorkspaceWriteMode {
		old, next = workspaceWritePredicateVersion, authenticationWorkspaceWritePredicateVersion
	}
	contract = strings.Replace(contract, `"version":"`+old+`"`, `"version":"`+next+`"`, 1)
	return strings.Replace(contract, followUpSelectionPolicy, followUpSelectionPolicy+AuthenticationPolicy, 1)
}

func AuthenticationInteractionContract() string {
	contract := strings.Replace(interactionContract(), "host clarification v7:", "host clarification v8:", 1)
	return strings.Replace(contract, followUpSelectionPolicy, followUpSelectionPolicy+AuthenticationPolicy, 1)
}

// FollowUpNativeContractForMode preserves the pre-authentication contract for
// consumers whose independently versioned predicates embed these exact bytes.
func FollowUpNativeContractForMode(mode string) string { return followUpNativeContract(mode) }

// Retained revisions preserve their exact contracts and completion behavior.
func FollowUpReference(mode string) predicateref.PredicateRef {
	version := predicateVersion
	if mode == WorkspaceWriteMode {
		version = workspaceWritePredicateVersion
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(followUpNativeContract(mode)))}
}

func FollowUpInteractionReference(mode string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: "interactive-v7", SHA256: taskdigest.ComputeSHA256([]byte(interactionContract() + mode + "\n"))}
}
