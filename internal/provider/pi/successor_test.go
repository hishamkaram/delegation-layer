package pi

import (
	"os"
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

func TestPiSuccessorUsesCurrentPolicyOnlyForPriorFreshDefaultPredecessors(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			fixture := newPiSuccessorFixture(t, mode)
			current, prior := picontract.ReferenceForMode(mode), picontract.PriorReferenceForMode(mode)
			upgraded := fixture.successor(prior)
			if !upgraded.Plan.Predicate.Equal(current) || !slices.Contains(upgraded.Plan.Arguments, "--session") {
				t.Fatalf("successor of prior default: %+v", upgraded.Plan)
			}
			// Only the predicate changes: the recorded launch contract is retained.
			recorded := fixture.recorded(prior)
			if !slices.Equal(recorded.Plan.Arguments, upgraded.Plan.Arguments) || !recorded.Plan.Predicate.Equal(prior) {
				t.Fatalf("recorded reconstruction changed: %+v", recorded.Plan)
			}
			if kept := fixture.successor(current); !kept.Plan.Predicate.Equal(current) {
				t.Fatalf("successor of a current predecessor: %+v", kept.Plan.Predicate)
			}
			for _, older := range picontract.RecoverableReferencesForMode(mode)[1:] {
				if kept := fixture.successor(older); !kept.Plan.Predicate.Equal(older) {
					t.Fatalf("successor of v%s was upgraded to %+v", older.Version, kept.Plan.Predicate)
				}
			}
		})
	}
}
