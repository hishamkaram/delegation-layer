package route

import (
	"encoding/json"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Select chooses the launch and the reference of request. A stored reference
// must belong to the request's own mode of use.
func Select(reference predicateref.PredicateRef, request taskspec.TaskRecord, data json.RawMessage) (ccrcontract.PreparationRevision, predicateref.PredicateRef, error) {
	mode, interactive := request.Mode, request.RequestedConfig.Interactive
	if reference == (predicateref.PredicateRef{}) {
		capabilities, err := routeCapabilitiesForFacts(data)
		if err != nil {
			return 0, predicateref.PredicateRef{}, err
		}
		launch := ccrcontract.LegacyPreparation
		if capabilities.ResumeRoute {
			launch = ccrcontract.ResumeRoutePreparation
		}
		return launch, ccrcontract.CurrentReference(mode, interactive, launch), nil
	}
	if ccrcontract.IsInteractionReference(mode, reference) != interactive {
		return 0, predicateref.PredicateRef{}, taskfault.ErrIdentityMismatch
	}
	contract, err := ccrcontract.PreparationForReference(reference, mode)
	if err != nil {
		return 0, predicateref.PredicateRef{}, err
	}
	if contract.Inspection == ccrcontract.LegacyInspection {
		if !legacyForwardedFlagsVerified(data) {
			return 0, predicateref.PredicateRef{}, providercontract.ErrProfileUnavailable
		}
		return contract.Launch, reference, nil
	}
	capabilities, err := routeCapabilitiesForFacts(data)
	if err != nil {
		return 0, predicateref.PredicateRef{}, err
	}
	if !routeCapabilitiesSupportLaunch(contract.Launch, capabilities) {
		return 0, predicateref.PredicateRef{}, fmt.Errorf("%w: %w", providercontract.ErrProfileUnavailable, providerrefusal.NativeFactsRefusalError{Reason: providerrefusal.NativeCapabilityChanged})
	}
	return contract.Launch, reference, nil
}

// routeCapabilitiesSupportLaunch is the single rule binding a route-inspected
// contract to an observed capability. The route-preserving launch requires
// --resume-route. The modeled launch never uses it, so a CCR that has gained
// the flag still supports the recorded modeled argv and predicate; selection
// never switches a recorded modeled contract to the route launch.
func routeCapabilitiesSupportLaunch(launch ccrcontract.PreparationRevision, capabilities Capabilities) bool {
	return launch != ccrcontract.ResumeRoutePreparation || capabilities.ResumeRoute
}

// refreshedFactsDecision lets a queued task whose exact recorded reference is
// a modeled route-inspected contract keep its admission when the same CCR
// later advertises --resume-route. Every other contract keeps exact equality.
func RefreshedFactsDecision(reference predicateref.PredicateRef, mode string) func(stored, fresh json.RawMessage) error {
	if reference == (predicateref.PredicateRef{}) {
		return nil
	}
	contract, err := ccrcontract.PreparationForReference(reference, mode)
	if err != nil || contract != (ccrcontract.Preparation{Launch: ccrcontract.LegacyPreparation, Inspection: ccrcontract.RouteInspection}) {
		return nil
	}
	return func(stored, fresh json.RawMessage) error {
		recorded, decodeErr := decodeRouteCapabilities(stored)
		if decodeErr != nil {
			return decodeErr
		}
		current, decodeErr := decodeRouteCapabilities(fresh)
		if decodeErr != nil {
			return decodeErr
		}
		if !routeCapabilitiesSupportLaunch(contract.Launch, current) || (recorded.ResumeRoute && !current.ResumeRoute) {
			return providerrefusal.NativeFactsRefusalError{Reason: providerrefusal.NativeCapabilityChanged}
		}
		return nil
	}
}

func routeCapabilitiesForFacts(data json.RawMessage) (Capabilities, error) {
	native, err := inspectionNativeFacts(data)
	if err != nil {
		return Capabilities{}, err
	}
	capabilities, err := decodeRouteCapabilities(native)
	if err != nil {
		return Capabilities{}, providercontract.ErrProfileUnavailable
	}
	return capabilities, nil
}

// decodeRouteCapabilities is the one strict decoder of the route inspection
// projection: a missing, null, duplicate, unknown, or mistyped field is
// invalid.
func decodeRouteCapabilities(native json.RawMessage) (Capabilities, error) {
	var capabilities Capabilities
	if err := controlrecord.DecodeStrict(native, &capabilities); err != nil {
		return Capabilities{}, providerrefusal.NativeFactsRefusalError{Reason: providerrefusal.NativeFactsInvalid}
	}
	return capabilities, nil
}

func legacyForwardedFlagsVerified(data json.RawMessage) bool {
	native, err := inspectionNativeFacts(data)
	if err != nil {
		return false
	}
	var facts struct {
		Verified bool `json:"forwarded_flags_verified"`
	}
	return json.Unmarshal(native, &facts) == nil && facts.Verified
}

func inspectionNativeFacts(data json.RawMessage) (json.RawMessage, error) {
	facts, err := providerfacts.DecodeInspectionFacts(data)
	if err != nil || facts.Runtime == nil || len(facts.Native) == 0 {
		return nil, providercontract.ErrProfileUnavailable
	}
	return facts.Native, nil
}
