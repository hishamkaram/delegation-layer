package upgradepreparation

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrfacts"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/providerinstall"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

// TestEligibleSourcePreparationDiffersOnlyByPredicate compares the production
// preparation of one successor request under each exact source and its target.
// The launch arguments, environment, roots, effective configuration, runtime
// capability, and inspection must be identical; only the predicate differs.
func TestEligibleSourcePreparationDiffersOnlyByPredicate(t *testing.T) {
	for _, testCase := range upgradetarget.Sources(t) {
		t.Run(testCase.Name, func(t *testing.T) {
			t.Parallel()
			environment := providerinstall.Inert(t, testCase.Executable())
			request := SuccessorRequest(t, testCase)
			source := prepareProduction(t, testCase, request, testCase.Source, commonprovider.Catalog.ExistingCandidate, environment)
			target := prepareProduction(t, testCase, request, testCase.Target, commonprovider.Catalog.ExistingCandidate, environment)
			if !source.predicate.Equal(testCase.Source) || !target.predicate.Equal(testCase.Target) {
				t.Fatalf("predicates source=%+v target=%+v", source.predicate, target.predicate)
			}
			source.predicate, target.predicate = predicateref.PredicateRef{}, predicateref.PredicateRef{}
			if !reflect.DeepEqual(source, target) {
				t.Errorf("preparation differs beyond the predicate in: %s", strings.Join(Differences(source, target), ", "))
			}
		})
	}
}

// TestSuccessorOfEligibleSourcePreparesTheCurrentTarget compares the new-task
// successor operation on a predecessor stored under each exact source with the
// exact preparation of a task stored under the target. The successor must be
// the same preparation, predicate included; the immutable reconstruction of the
// source keeps its own predicate. An OpenCode successor changes launch dialect;
// The app ACP continuation tests own its preparation contract.
func TestSuccessorOfEligibleSourcePreparesTheCurrentTarget(t *testing.T) {
	for _, testCase := range upgradetarget.SameWire(upgradetarget.Sources(t)) {
		t.Run(testCase.Name, func(t *testing.T) {
			t.Parallel()
			environment := providerinstall.Inert(t, testCase.Executable())
			request := SuccessorRequest(t, testCase)
			successor := prepareProduction(t, testCase, request, testCase.Source, commonprovider.Catalog.SuccessorCandidate, environment)
			want := prepareProduction(t, testCase, request, testCase.Target, commonprovider.Catalog.ExistingCandidate, environment)
			if !successor.predicate.Equal(testCase.Target) {
				t.Fatalf("successor predicate %+v, want %+v", successor.predicate, testCase.Target)
			}
			if !reflect.DeepEqual(successor, want) {
				t.Errorf("successor preparation differs from the target preparation in: %s", strings.Join(Differences(successor, want), ", "))
			}
		})
	}
}

// TestCCROutputUpgradeSourcesKeepTheirLaunchAcrossRouteCapabilityChanges
// keeps each CCR source and target bound to the launch its contract records,
// for reconstruction and for a new successor alike. A route-preserving
// contract refuses a CLI without --resume-route, which its launch requires. A
// modeled contract never uses that flag, so a CLI that has gained it keeps the
// modeled argv and predicate instead of switching to the route launch.
func TestCCROutputUpgradeSourcesKeepTheirLaunchAcrossRouteCapabilityChanges(t *testing.T) {
	operations := map[string]candidateSource{
		"existing":  commonprovider.Catalog.ExistingCandidate,
		"successor": commonprovider.Catalog.SuccessorCandidate,
	}
	for _, testCase := range upgradetarget.CCR(t) {
		for _, reference := range []predicateref.PredicateRef{testCase.Source, testCase.Target} {
			for name, prepare := range operations {
				t.Run(testCase.Name+"/"+reference.Version+"/"+name, func(t *testing.T) {
					requireCCRRouteCapabilityChangeHandled(t, testCase, reference, prepare)
				})
			}
		}
	}
}

// requireCCRRouteCapabilityChangeHandled finalizes the candidate prepared from
// a record stored under reference with the recorded route capability and with
// the opposite one. A route contract refuses the removed capability as an
// unavailable profile; a modeled contract accepts the added capability with
// the same modeled launch and predicate.
func requireCCRRouteCapabilityChangeHandled(t *testing.T, testCase upgradetarget.Case, reference predicateref.PredicateRef, prepare candidateSource) {
	t.Helper()
	environment := providerinstall.Inert(t, testCase.Executable())
	request := SuccessorRequest(t, testCase)
	catalog := nativecatalog.New()
	fresh, err := catalog.Candidate(request, environment)
	if err != nil {
		t.Fatal(err)
	}
	seed := tasktaskmeta.NewMeta(request, Admit(t, testCase, fresh), supervisorref.SupervisorRef{}, "/runner", metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	seed.Predicate = reference
	candidate, err := prepare(catalog, request, seed, environment)
	if err != nil {
		t.Fatal(err)
	}
	// Only a modeled contract carries the queued-launch decision, and the
	// catalog forwards the provider's own decision.
	if decide := candidate.AcceptRefreshedNativeFacts; testCase.Route != (decide == nil) ||
		(decide != nil && decide(json.RawMessage(`{"resume_route":false}`), json.RawMessage(`{"resume_route":true}`)) != nil) {
		t.Fatalf("refreshed-facts decision present=%v for route=%v", decide != nil, testCase.Route)
	}
	recorded, err := candidate.Finalize(ccrfacts.Encode(t, candidate, testCase.Route), time.Now())
	if err != nil {
		t.Fatalf("recorded capability was refused: %v", err)
	}
	changed, err := candidate.Finalize(ccrfacts.Encode(t, candidate, !testCase.Route), time.Now())
	if testCase.Route {
		if !errors.Is(err, providercontract.ErrProfileUnavailable) {
			t.Errorf("removed route capability error=%v, want %v", err, providercontract.ErrProfileUnavailable)
		}
		return
	}
	if err != nil {
		t.Fatalf("added route capability was refused: %v", err)
	}
	if !changed.Plan.Predicate.Equal(recorded.Plan.Predicate) || !slices.Equal(changed.Plan.Arguments, recorded.Plan.Arguments) ||
		!slices.Contains(changed.Plan.Arguments, "--model") || slices.Contains(changed.Plan.Arguments, "--resume-route") {
		t.Fatalf("added route capability changed the modeled launch: %+v %q, recorded %+v %q",
			changed.Plan.Predicate, changed.Plan.Arguments, recorded.Plan.Predicate, recorded.Plan.Arguments)
	}
}

// TestCCROutputUpgradeSourcesKeepOriginalContinuationValidator keeps the
// predecessor-owned validator authoritative: a route-preserving predecessor
// refuses a model change and a modeled predecessor still allows an override.
func TestCCROutputUpgradeSourcesKeepOriginalContinuationValidator(t *testing.T) {
	for _, testCase := range upgradetarget.Sources(t) {
		if testCase.Provider != ccrcontract.Provider {
			continue
		}
		t.Run(testCase.Name, func(t *testing.T) {
			predecessor := SuccessorRequest(t, testCase)
			predecessor.PriorSession = nil
			successor := SuccessorRequest(t, testCase)
			successor.RequestedConfig.Model = "changed-alias"
			err := nativecatalog.New().ValidateContinuation(predecessor, metarecord.MetaRecord{Predicate: testCase.Source}, successor)
			if testCase.Route && err == nil {
				t.Error("route-preserving predecessor accepted a model change")
			}
			if !testCase.Route && err != nil {
				t.Errorf("modeled predecessor refused its allowed override: %v", err)
			}
		})
	}
}
