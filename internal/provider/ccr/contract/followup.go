package contract

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// advisoryReference freezes both the CCR launch text and its embedded Claude
// advisory contract. These principal-only references remain replay-only.
func AdvisoryReference(mode string, preservesRoute bool) predicateref.PredicateRef {
	version := advisoryModeledPredicateVersion
	if preservesRoute {
		version = advisoryPredicateVersion
	}
	contract := ccrContract(version, clcontract.AdvisoryNativeContractForMode(mode), preservesRoute)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// projectionReference freezes the route-preserving v7 launch text with
// Claude's projection contract, sealed before failed-request classification.
// Only read-only tasks were admitted under it (digest
// c70936cf9a3b1a247ffd12403675dbc714bec8bb0a4179e85b6f348d918cf0cf); no other
// mode or launch shape has a projection revision. It is replay-only.
func ProjectionReference(mode string) predicateref.PredicateRef {
	if mode != config.ModeReadOnly {
		return predicateref.PredicateRef{}
	}
	contract := ccrContract(CurrentPredicateVersion, clcontract.ProjectionNativeContractForMode(mode), true)
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: CurrentPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// isProjectionReference reports whether reference is the projection revision
// of mode. The explicit mode guard keeps the zero reference of an unsupported
// mode from matching.
func IsProjectionReference(mode string, reference predicateref.PredicateRef) bool {
	return mode == config.ModeReadOnly && reference.Equal(ProjectionReference(mode))
}
