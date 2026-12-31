package pi

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	piruntime "github.com/hishamkaram/delegation-layer/internal/provider/pi/runtime"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestPiReconstructionKeepsPriorFreshDefaultRecordsOnTheirRecordedPredicate(t *testing.T) {
	for _, reference := range []predicateref.PredicateRef{picontract.ReadOnlyV6Reference(), picontract.WorkspaceWriteV8Reference()} {
		for _, effort := range []string{"", "default", "off", "minimal", "low", "medium", "high", "xhigh", "max"} {
			t.Run(reference.Mode+"/effort="+effort, func(t *testing.T) {
				testPiPriorEffortReconstruction(t, reference, effort)
			})
		}
	}
}

func testPiPriorEffortReconstruction(t *testing.T, reference predicateref.PredicateRef, effort string) {
	t.Helper()
	registry, err := predicate.New(Registration().Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	request, now := profileReconstructionFixture(t, reference.Mode)
	request.RequestedConfig.Model = "fixture-model"
	request.RequestedConfig.Effort = effort
	fresh := finalizeProfile(t, mustPrepareCandidate(t, request), now)
	if !fresh.Plan.Predicate.Equal(picontract.ReferenceForMode(reference.Mode)) || fresh.Plan.Predicate.Equal(reference) {
		t.Fatalf("fresh admission predicate=%+v", fresh.Plan.Predicate)
	}
	candidate, err := PrepareExistingCandidate(request, taskmeta.MetaRecord{Predicate: reference, EffectiveConfig: fresh.Effective}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	rebuilt := finalizeProfile(t, candidate, now)
	// v6/v8 use the current launch profile but retain their recorded
	// predicate and frozen interpretation of native outcome fields.
	if !rebuilt.Plan.Predicate.Equal(reference) || !slices.Equal(rebuilt.Plan.Arguments, fresh.Plan.Arguments) || !effectivepolicy.CompareEffectiveConfigs(rebuilt.Effective, fresh.Effective) {
		t.Fatal("prior record reconstruction changed predicate, argv or effective configuration")
	}
	wantFlags := piruntime.RuntimeRequirements(reference.Mode).RequiredFlags
	if candidate.Inspection == nil || candidate.Inspection.Runtime == nil || !slices.Equal(candidate.Inspection.Runtime.RequiredFlags, wantFlags) {
		t.Fatal("prior record runtime requirements changed")
	}
	frozen, err := registry.Resolve(rebuilt.Plan.Predicate)
	if err != nil {
		t.Fatal(err)
	}
	current, err := registry.Resolve(fresh.Plan.Predicate)
	if err != nil {
		t.Fatal(err)
	}
	stdout := pievidence.WithLines(pievidence.Stream(pifixture.UUID, "frozen answer", true), `{"type":"agent_settled","aborted":true}`)
	pievidence.RequireCommitted(t, pievidence.Evaluate(t, frozen, stdout), "frozen answer")
	pievidence.RequireRejected(t, pievidence.Evaluate(t, current, stdout), "provider-failed")
}

type piSuccessorFixture struct {
	t       *testing.T
	catalog commonprovider.Catalog
	request taskspec.TaskRecord
	fresh   providerprofile.PreparedProfile
	now     time.Time
}

func newPiSuccessorFixture(t *testing.T, mode string) piSuccessorFixture {
	t.Helper()
	request, now := profileReconstructionFixture(t, mode)
	fresh := finalizeProfile(t, mustPrepareCandidate(t, request), now)
	request.PriorSession = &taskspec.PriorSession{Provider: picontract.Provider, ConversationID: pifixture.UUID, PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	catalog, err := commonprovider.NewCatalog(Registration())
	if err != nil {
		t.Fatal(err)
	}
	return piSuccessorFixture{t: t, catalog: catalog, request: request, fresh: fresh, now: now}
}

func (f piSuccessorFixture) meta(predecessor predicateref.PredicateRef) taskmeta.MetaRecord {
	return taskmeta.MetaRecord{Predicate: predecessor, EffectiveConfig: f.fresh.Effective}
}

func (f piSuccessorFixture) successor(predecessor predicateref.PredicateRef) providerprofile.PreparedProfile {
	f.t.Helper()
	candidate, err := f.catalog.SuccessorCandidate(f.request, f.meta(predecessor), os.Environ())
	if err != nil {
		f.t.Fatal(err)
	}
	return finalizeProfile(f.t, candidate, f.now)
}

func (f piSuccessorFixture) recorded(predecessor predicateref.PredicateRef) providerprofile.PreparedProfile {
	f.t.Helper()
	candidate, err := f.catalog.ExistingCandidate(f.request, f.meta(predecessor), os.Environ())
	if err != nil {
		f.t.Fatal(err)
	}
	return finalizeProfile(f.t, candidate, f.now)
}

// A session moves between ordinary and interactive tasks in both directions.
// Only the transport and the rule that reads its output follow the new task.
func TestPiSuccessorFollowsItsOwnTransport(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		fixture := newPiSuccessorFixture(t, mode)
		ordinary, interactive := picontract.ReferenceForMode(mode), picontract.InteractiveReference(mode)
		for _, predecessor := range []predicateref.PredicateRef{ordinary, interactive, picontract.ReferenceForVersion(mode, "9")} {
			t.Run(mode+"/after-"+predecessor.Version, func(t *testing.T) {
				fixture := fixture
				fixture.t = t
				text := fixture.successor(predecessor)
				fixture.request.RequestedConfig.Interactive = true
				live := fixture.successor(predecessor)
				if !text.Plan.Predicate.Equal(ordinary) || text.Identity == nil || text.Interaction != nil {
					t.Fatalf("ordinary successor: %+v", text.Plan)
				}
				if !live.Plan.Predicate.Equal(interactive) || live.Identity != nil || live.Interaction == nil {
					t.Fatalf("interactive successor: %+v", live.Plan)
				}
				requireOnlyTransportDiffers(t, text.Plan.Arguments, live.Plan.Arguments)
				if !slices.Equal(text.Plan.Environment, live.Plan.Environment) {
					t.Fatal("the transport changed the launch environment")
				}
			})
		}
	}
}

// An interactive successor speaks RPC, which no earlier rule can read, so it is
// prepared like a fresh task whatever its predecessor was recorded under.
func TestPiInteractiveSuccessorOfAnOlderRecordTakesTheCurrentProfile(t *testing.T) {
	for mode, versions := range map[string][]string{
		picontract.ModeReadOnly:       {"2", "3", "4", "5", "6", "9"},
		picontract.ModeWorkspaceWrite: {"3", "4", "5", "7", "8", "9"},
	} {
		fixture := newPiSuccessorFixture(t, mode)
		fixture.request.RequestedConfig.Interactive = true
		candidate, err := fixture.catalog.Candidate(fixture.request, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		fresh := finalizeProfile(t, candidate, fixture.now)
		predecessors := map[string]taskmeta.MetaRecord{"legacy": {Predicate: picontract.LegacyReference()}}
		for _, version := range versions {
			predecessors["v"+version] = fixture.meta(picontract.ReferenceForVersion(mode, version))
		}
		for name, predecessor := range predecessors {
			t.Run(mode+"/after-"+name, func(t *testing.T) {
				candidate, err := fixture.catalog.SuccessorCandidate(fixture.request, predecessor, os.Environ())
				if err != nil {
					t.Fatal(err)
				}
				live := finalizeProfile(t, candidate, fixture.now)
				if !reflect.DeepEqual(live.Plan, fresh.Plan) || !effectivepolicy.CompareEffectiveConfigs(live.Effective, fresh.Effective) || live.Interaction == nil {
					t.Fatalf("successor %+v, fresh %+v", live.Plan, fresh.Plan)
				}
			})
		}
	}
}

func requireOnlyTransportDiffers(t *testing.T, ordinary, interactive []string) {
	t.Helper()
	if !slices.Equal(ordinary[:2], []string{"--mode", "json"}) || !slices.Equal(interactive[:2], []string{"--mode", "rpc"}) ||
		!slices.Equal(ordinary[2:], interactive[2:]) || !slices.Contains(interactive, pifixture.UUID) {
		t.Fatalf("ordinary %q, interactive %q", ordinary, interactive)
	}
}

// A recorded task never changes its transport, because its rule cannot read
// the other output.
func TestPiRecordedTaskKeepsItsTransport(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		fixture := newPiSuccessorFixture(t, mode)
		if _, err := PrepareExistingCandidate(fixture.request, fixture.meta(picontract.InteractiveReference(mode)), os.Environ()); !errors.Is(err, picontract.ErrUnsupportedProfile) {
			t.Fatalf("ordinary %s task with an interactive record: %v", mode, err)
		}
		fixture.request.RequestedConfig.Interactive = true
		if kept := fixture.recorded(picontract.InteractiveReference(mode)); !kept.Plan.Predicate.Equal(picontract.InteractiveReference(mode)) || kept.Interaction == nil {
			t.Fatalf("interactive %s record: %+v", mode, kept.Plan)
		}
		for _, stored := range append(picontract.RecoverableReferencesForMode(mode), picontract.ReferenceForMode(mode)) {
			if _, err := PrepareExistingCandidate(fixture.request, fixture.meta(stored), os.Environ()); !errors.Is(err, picontract.ErrUnsupportedProfile) {
				t.Fatalf("interactive %s task with a v%s record: %v", mode, stored.Version, err)
			}
		}
	}
}

// requireUpgrade checks that only the predicate of a successor changes: it
// keeps the launch that was recorded under prior.
func (f piSuccessorFixture) requireUpgrade(prior, current predicateref.PredicateRef) {
	f.t.Helper()
	upgraded := f.successor(prior)
	if !upgraded.Plan.Predicate.Equal(current) || !slices.Contains(upgraded.Plan.Arguments, "--session") {
		f.t.Fatalf("successor of v%s: %+v", prior.Version, upgraded.Plan)
	}
	recorded := f.recorded(prior)
	if !slices.Equal(recorded.Plan.Arguments, upgraded.Plan.Arguments) || !recorded.Plan.Predicate.Equal(prior) {
		f.t.Fatalf("recorded v%s reconstruction changed: %+v", prior.Version, recorded.Plan)
	}
}

func TestPiSuccessorUsesCurrentPolicyOnlyForPriorFreshDefaultPredecessors(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			fixture := newPiSuccessorFixture(t, mode)
			current := picontract.ReferenceForMode(mode)
			for _, prior := range []predicateref.PredicateRef{picontract.ReferenceForVersion(mode, "9"), picontract.PreOutcomeReferenceForMode(mode)} {
				fixture.requireUpgrade(prior, current)
			}
			if kept := fixture.successor(current); !kept.Plan.Predicate.Equal(current) {
				t.Fatalf("successor of a current predecessor: %+v", kept.Plan.Predicate)
			}
			for _, older := range picontract.RecoverableReferencesForMode(mode)[2:] {
				if kept := fixture.successor(older); !kept.Plan.Predicate.Equal(older) {
					t.Fatalf("successor of v%s was upgraded to %+v", older.Version, kept.Plan.Predicate)
				}
			}
		})
	}
}
