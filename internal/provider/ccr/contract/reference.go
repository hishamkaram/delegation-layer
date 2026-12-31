package contract

import (
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const Provider = "ccr:print"

const (
	advisoryPredicateVersion              = "ccr-foreground-v6"
	advisoryModeledPredicateVersion       = "ccr-foreground-v6-modeled"
	CurrentPredicateVersion               = "ccr-foreground-v7"
	ModeledPredicateVersion               = "ccr-foreground-v7-modeled"
	scopedPredicateVersion                = "ccr-foreground-v5"
	scopedModeledPredicateVersion         = "ccr-foreground-v5-modeled"
	preAttributionPredicateVersion        = "ccr-foreground-v4"
	preAttributionModeledPredicateVersion = "ccr-foreground-v4-modeled"
	preCredentialPredicateVersion         = "ccr-foreground-v3"
	preCredentialModeledPredicateVersion  = "ccr-foreground-v3-modeled"
	previousPredicateVersion              = "ccr-foreground-v2"
	historicalPredicateVersion            = "ccr-foreground-v1"
)

type PreparationRevision uint8

const (
	LegacyPreparation PreparationRevision = iota + 1
	ResumeRoutePreparation
)

type inspectionRevision uint8

const (
	LegacyInspection inspectionRevision = iota + 1
	RouteInspection
)

type Preparation struct {
	Launch     PreparationRevision
	Inspection inspectionRevision
}

// Reference binds fresh CCR foreground completion to the current follow-up
// native Claude stream contract, including CCR's own exit status and
// adapter/session identity.
func Reference(mode string) predicateref.PredicateRef {
	contract := ccrContract(CurrentPredicateVersion, clcontract.FollowUpNativeContractForMode(mode), true)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: CurrentPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// modeledReference identifies tasks admitted by the route-capability probe
// when the installed CCR does not expose --resume-route. Their launch remains
// modeled explicitly, while reconstruction must replay the route probe that
// selected that fallback.
func ModeledReference(mode string) predicateref.PredicateRef {
	contract := ccrContract(ModeledPredicateVersion, clcontract.FollowUpNativeContractForMode(mode), false)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: ModeledPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// scopedReference identifies credential-aware CCR tasks sealed under Claude's
// scoped attributed policy and strict wire. Its bytes embed that frozen
// contract so the recorded digest and replay remain unchanged.
func ScopedReference(mode string, preservesRoute bool) predicateref.PredicateRef {
	version := scopedModeledPredicateVersion
	if preservesRoute {
		version = scopedPredicateVersion
	}
	contract := ccrContract(version, clcontract.ScopedNativeContractForMode(mode), preservesRoute)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// preAttributionReference identifies credential-aware CCR tasks sealed under
// Claude's single-result completion policy. Its bytes embed that frozen
// contract so the recorded digest and replay remain unchanged.
func PreAttributionReference(mode string, preservesRoute bool) predicateref.PredicateRef {
	version := preAttributionModeledPredicateVersion
	if preservesRoute {
		version = preAttributionPredicateVersion
	}
	contract := ccrContract(version, clcontract.PreAttributionNativeContractForMode(mode), preservesRoute)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func PreCredentialReference(mode string, preservesRoute bool) predicateref.PredicateRef {
	version := preCredentialModeledPredicateVersion
	if preservesRoute {
		version = preCredentialPredicateVersion
	}
	contract := ccrContract(version, clcontract.PreAttributionNativeContractForMode(mode), preservesRoute)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// previousReference identifies tasks admitted before CCR gained its dedicated
// route-preserving continuation flag. Their launch contract remains intact on
// reconstruction, including the original model and provider-only auth flags.
func PreviousReference(mode string) predicateref.PredicateRef {
	contract := ccrContract(previousPredicateVersion, clcontract.PreviousNativeContractForMode(mode), false)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: previousPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// HistoricalReference identifies CCR evidence sealed under the pre-issue47
// Claude parser. It remains registered solely so sealed tasks can replay.
func HistoricalReference(mode string) predicateref.PredicateRef {
	contract := ccrContract(historicalPredicateVersion, clcontract.HistoricalNativeContractForMode(mode), false)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: historicalPredicateVersion, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

func ccrContract(version, claudeContract string, preservesRoute bool) string {
	if claudeContract == "" {
		return ""
	}
	contract := version + "\nprovider-only; explicit alias; foreground exit must succeed; session provider is ccr:print"
	if preservesRoute {
		contract += "; exact continuations retain the recorded CCR route"
	}
	if version == CurrentPredicateVersion || version == ModeledPredicateVersion ||
		version == advisoryPredicateVersion || version == advisoryModeledPredicateVersion ||
		version == scopedPredicateVersion || version == scopedModeledPredicateVersion ||
		version == preAttributionPredicateVersion || version == preAttributionModeledPredicateVersion ||
		version == interactivePredicateVersion || version == interactiveModeledPredicateVersion {
		contract += "; native credential resolution failure exits 77 and becomes authentication-unavailable without a session"
	}
	return contract + "\n" + claudeContract
}
