package contract

import (
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const (
	interactivePredicateVersion        = "ccr-interactive-v1"
	interactiveModeledPredicateVersion = "ccr-interactive-v1-modeled"
)

// InteractionReference binds an interactive CCR task to Claude's guidance
// contract, CCR's own exit status and the adapter identity. As for ordinary
// tasks, a modeled reference names the explicit route of a CCR that did not
// offer --resume-route.
func InteractionReference(mode string, preservesRoute bool) predicateref.PredicateRef {
	version := interactiveModeledPredicateVersion
	if preservesRoute {
		version = interactivePredicateVersion
	}
	contract := ccrContract(version, clcontract.GuidanceInteractionContract(), preservesRoute)
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract + mode + "\n"))}
}

// IsInteractionReference reports whether reference is an interactive one of mode.
func IsInteractionReference(mode string, reference predicateref.PredicateRef) bool {
	return reference.Equal(InteractionReference(mode, true)) || reference.Equal(InteractionReference(mode, false))
}

// CurrentReference selects the contract of a new turn from its mode of use and
// its launch shape.
func CurrentReference(mode string, interactive bool, launch PreparationRevision) predicateref.PredicateRef {
	preservesRoute := launch == ResumeRoutePreparation
	switch {
	case interactive:
		return InteractionReference(mode, preservesRoute)
	case preservesRoute:
		return Reference(mode)
	default:
		return ModeledReference(mode)
	}
}
