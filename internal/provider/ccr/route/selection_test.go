package route

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// modeledRouteReferences are the exact recorded references whose modeled
// launch is checked by the route inspection.
func modeledRouteReferences(mode string) []predicateref.PredicateRef {
	return []predicateref.PredicateRef{ccrcontract.ModeledReference(mode), ccrcontract.AdvisoryReference(mode, false), ccrcontract.ScopedReference(mode, false), ccrcontract.PreAttributionReference(mode, false), ccrcontract.PreCredentialReference(mode, false)}
}

// TestRefreshedFactsDecisionBelongsOnlyToModeledRouteContracts supplies the
// decision only for an exact modeled reference with route inspection: a fresh
// admission, a route-preserving launch, and a legacy inspection keep exact
// fact equality.
func TestRefreshedFactsDecisionBelongsOnlyToModeledRouteContracts(t *testing.T) {
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		for _, reference := range modeledRouteReferences(mode) {
			if RefreshedFactsDecision(reference, mode) == nil {
				t.Errorf("%s has no refreshed-facts decision", reference.Version)
			}
		}
		exact := []predicateref.PredicateRef{
			{},
			ccrcontract.Reference(mode), ccrcontract.AdvisoryReference(mode, true), ccrcontract.ScopedReference(mode, true), ccrcontract.PreAttributionReference(mode, true),
			ccrcontract.PreCredentialReference(mode, true), ccrcontract.PreviousReference(mode), ccrcontract.HistoricalReference(mode),
			{Adapter: ccrcontract.Provider, Mode: mode, Version: "unknown", SHA256: taskdigest.ComputeSHA256([]byte("unknown"))},
		}
		for _, reference := range exact {
			if RefreshedFactsDecision(reference, mode) != nil {
				t.Errorf("%q gained a refreshed-facts decision", reference.Version)
			}
		}
	}
}

// TestModeledRouteDecisionAcceptsOnlyAnAddedRouteCapability accepts the
// recorded capability and its addition, refuses a removal as a capability
// change, and refuses every malformed projection as invalid.
func TestModeledRouteDecisionAcceptsOnlyAnAddedRouteCapability(t *testing.T) {
	decide := RefreshedFactsDecision(ccrcontract.ModeledReference(config.ModeReadOnly), config.ModeReadOnly)
	without, with := json.RawMessage(`{"resume_route":false}`), json.RawMessage(`{"resume_route":true}`)
	for name, pair := range map[string][2]json.RawMessage{"unchanged": {without, without}, "added": {without, with}} {
		if err := decide(pair[0], pair[1]); err != nil {
			t.Errorf("%s capability refused: %v", name, err)
		}
	}
	if reason, ok := providerrefusal.NativeFactsRefusal(decide(with, without)); !ok || reason != providerrefusal.NativeCapabilityChanged {
		t.Errorf("removed capability reason=%d ok=%v", reason, ok)
	}
	for name, projection := range map[string]string{
		"missing":   `{}`,
		"null":      `{"resume_route":null}`,
		"wrong":     `{"resume_route":"true"}`,
		"duplicate": `{"resume_route":false,"resume_route":true}`,
		"unknown":   `{"resume_route":true,"other":true}`,
		"not json":  `{`,
	} {
		for side, err := range map[string]error{"stored": decide(json.RawMessage(projection), with), "fresh": decide(without, json.RawMessage(projection))} {
			if reason, ok := providerrefusal.NativeFactsRefusal(err); !ok || reason != providerrefusal.NativeFactsInvalid {
				t.Errorf("%s %s projection reason=%d ok=%v err=%v", side, name, reason, ok, err)
			}
		}
	}
}

// TestRouteSelectorKeepsMalformedFactsDistinctFromCapabilityChange keeps the
// selector's unavailable identity for malformed facts without labeling them a
// capability change.
func TestRouteSelectorKeepsMalformedFactsDistinctFromCapabilityChange(t *testing.T) {
	for _, reference := range []predicateref.PredicateRef{ccrcontract.Reference(config.ModeReadOnly), ccrcontract.ModeledReference(config.ModeReadOnly)} {
		facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: "/bin/ccr", SHA256: taskdigest.ComputeSHA256([]byte("ccr")), Version: "fixture"},
			json.RawMessage(`{"resume_route":null}`))
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = Select(reference, taskspec.TaskRecord{Mode: config.ModeReadOnly}, facts)
		if !errors.Is(err, providercontract.ErrProfileUnavailable) || providerrefusal.NativeCapabilityUnavailable(err) {
			t.Errorf("%s malformed facts error=%v", reference.Version, err)
		}
	}
}
