package claude

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clprofilefixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/profilefixture"
	clprojectionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/projectionfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const (
	// projectionCorrectionStart and projectionCorrectionEnd bound the
	// failed-request and quota clause that the current revisions append to the
	// frozen projection policy.
	projectionCorrectionStart = "; a result with subtype success and is_error true is the documented failed final request"
	projectionCorrectionEnd   = "or has any other status"
)

// TestProjectionRevisionsAreFrozenReplayOnlyIdentities proves the recorded
// digests are the current bytes without the correction clause, that the
// catalog resolves each exact reference to a replay-only interpreter, that
// the current references keep their exact digests, and that a changed digest,
// version, or mode resolves nothing.
func TestProjectionRevisionsAreFrozenReplayOnlyIdentities(t *testing.T) {
	catalog, err := commonprovider.NewCatalog(Registration())
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range clprojectionfixture.All() {
		current := clcontract.FollowUpNativeContractForMode(revision.Mode)
		start, end := strings.Index(current, projectionCorrectionStart), strings.Index(current, projectionCorrectionEnd)
		if start < 0 || end < start || taskdigest.ComputeSHA256([]byte(current[:start]+current[end+len(projectionCorrectionEnd):])) != revision.Digest {
			t.Fatalf("%s frozen projection bytes no longer derive from the current contract", revision.Mode)
		}
		if reference := clcontract.FollowUpReference(revision.Mode); reference != clprojectionfixture.Reference(revision.Mode, revision.Version, revision.Current) {
			t.Fatalf("%s current reference changed: %+v", revision.Mode, reference)
		}
		requireReplayOnlyProjection(t, catalog.Registry(), revision)
		for name, changed := range projectionRefusedReferences(revision.Mode) {
			if _, changedErr := catalog.Registry().Resolve(changed); changedErr == nil {
				t.Fatalf("%s %s reference resolved", revision.Mode, name)
			}
		}
	}
}

// requireReplayOnlyProjection requires registry to resolve the recorded
// reference of revision to an interpreter that is neither a recovery source
// nor a recovery target.
func requireReplayOnlyProjection(t *testing.T, registry predicate.Registry, revision clprojectionfixture.Revision) {
	t.Helper()
	reference := clprojectionfixture.Reference(revision.Mode, revision.Version, revision.Digest)
	interpreter, err := registry.Resolve(reference)
	if err != nil || !interpreter.Reference().Equal(reference) {
		t.Fatalf("%s recorded projection reference is not registered: %v", revision.Mode, err)
	}
	if _, err = registry.ResolveRecovery(reference); !errors.Is(err, predicate.ErrRecoveryUnsupported) {
		t.Fatalf("%s projection revision became a recovery source: %v", revision.Mode, err)
	}
	frozen, ok := interpreter.(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatalf("%s projection revision lost its recovery contract", revision.Mode)
	}
	if _, err = frozen.Recover(clevidence.Input(nil, clcontract.ReferenceForMode(revision.Mode)), &clevidence.Evidence{}, new(strings.Builder)); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("%s projection revision became a recovery target: %v", revision.Mode, err)
	}
}

// projectionRefusedReferences are near misses of mode's recorded projection
// reference that no interpreter owns.
func projectionRefusedReferences(mode string) map[string]predicateref.PredicateRef {
	revisions := clprojectionfixture.All()
	own, other := revisions[0], revisions[1]
	if mode == clcontract.WorkspaceWriteMode {
		own, other = other, own
	}
	altered := []byte(own.Digest)
	altered[len(altered)-1] ^= 1
	return map[string]predicateref.PredicateRef{
		"altered digest":   clprojectionfixture.Reference(mode, own.Version, string(altered)),
		"other version":    clprojectionfixture.Reference(mode, other.Version, own.Digest),
		"other mode label": clprojectionfixture.Reference(other.Mode, own.Version, own.Digest),
		"other digest":     clprojectionfixture.Reference(mode, own.Version, other.Digest),
	}
}

// TestProjectionPredecessorsContinueThroughTheCatalog prepares a successor and
// a reconstruction through the production catalog for each recorded
// projection reference, with the permission recorded by its task and with the
// permission derived from the reference alone. The successor is exactly the
// fresh catalog admission of the same exact-session request; reconstruction
// keeps the recorded reference, permission, environment, and relaxed probe.
func TestProjectionPredecessorsContinueThroughTheCatalog(t *testing.T) {
	catalog, err := commonprovider.NewCatalog(Registration())
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range clprojectionfixture.All() {
		continuation := projectionContinuation{catalog: catalog, fixture: newSuccessorFixture(t, revision.Mode), caller: newSuccessorCaller(t, "successor"), revision: revision}
		continuation.fresh = catalogAdmission(t, "fresh", func() (providercandidate.ProfileCandidate, error) {
			return catalog.Candidate(continuation.fixture.request, continuation.caller.values)
		})
		for name, approval := range map[string]string{"recorded approval": revision.Approval, "derived approval": ""} {
			t.Run(revision.Mode+"/"+name, func(t *testing.T) { continuation.requireContinues(t, approval) })
		}
		for name, changed := range projectionRefusedReferences(revision.Mode) {
			t.Run(revision.Mode+"/refused "+name, func(t *testing.T) { continuation.requireRefused(t, changed) })
		}
	}
}

// projectionContinuation is one mode's admitted predecessor record, the
// hermetic successor caller, and the fresh catalog admission of the same
// exact-session request under that caller.
type projectionContinuation struct {
	catalog  commonprovider.Catalog
	fixture  successorFixture
	caller   successorCaller
	fresh    providerprofile.PreparedProfile
	revision clprojectionfixture.Revision
}

// requireContinues stores the recorded projection reference with approval as
// the recorded permission, or none, and requires the successor to be the fresh
// current admission while reconstruction keeps the recorded contract.
func (c projectionContinuation) requireContinues(t *testing.T, approval string) {
	t.Helper()
	revision, source := c.revision, clprojectionfixture.Reference(c.revision.Mode, c.revision.Version, c.revision.Digest)
	meta := c.fixture.meta
	meta.Predicate, meta.Approval, meta.EffectiveConfig.Approval = source, approval, approval
	successor := catalogAdmission(t, "successor", func() (providercandidate.ProfileCandidate, error) {
		return c.catalog.SuccessorCandidate(c.fixture.request, meta, c.caller.values)
	})
	if successor.Plan.Predicate != clcontract.ReferenceForMode(revision.Mode) || successor.Effective.Approval != revision.Approval {
		t.Fatalf("successor predicate=%+v approval=%q", successor.Plan.Predicate, successor.Effective.Approval)
	}
	requireSameAdmission(t, "successor", successor, c.fresh)
	existing, err := c.catalog.ExistingCandidate(c.fixture.request, meta, os.Environ())
	if err != nil {
		t.Fatalf("reconstruction refused the recorded projection reference: %v", err)
	}
	clprofilefixture.RequireRuntimeProbeDefinition(t, existing.Inspection, []string{"--print"})
	rebuilt := catalogAdmission(t, "reconstruction", func() (providercandidate.ProfileCandidate, error) { return existing, nil })
	keptEnvironment := slices.Equal(rebuilt.Plan.Environment, c.fixture.meta.Environment)
	if !rebuilt.Plan.Predicate.Equal(source) || rebuilt.Effective.Approval != revision.Approval || !keptEnvironment {
		t.Fatalf("reconstruction predicate=%+v approval=%q kept environment=%t", rebuilt.Plan.Predicate, rebuilt.Effective.Approval, keptEnvironment)
	}
}

// requireRefused requires both successor preparation and reconstruction of a
// record carrying changed to refuse it as an unsupported profile.
func (c projectionContinuation) requireRefused(t *testing.T, changed predicateref.PredicateRef) {
	t.Helper()
	meta := c.fixture.meta
	meta.Predicate = changed
	if _, err := c.catalog.SuccessorCandidate(c.fixture.request, meta, c.caller.values); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
		t.Fatalf("successor accepted %+v: %v", changed, err)
	}
	if _, err := c.catalog.ExistingCandidate(c.fixture.request, meta, os.Environ()); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
		t.Fatalf("reconstruction accepted %+v: %v", changed, err)
	}
}

// catalogAdmission prepares a candidate through the catalog and returns its
// static admission, which the catalog binds to its registry.
func catalogAdmission(t *testing.T, label string, prepare func() (providercandidate.ProfileCandidate, error)) providerprofile.PreparedProfile {
	t.Helper()
	candidate, err := prepare()
	if err != nil {
		t.Fatalf("%s preparation refused the recorded projection reference: %v", label, err)
	}
	if candidate.Admit == nil {
		t.Fatalf("%s candidate does not expose static admission", label)
	}
	admitted, err := candidate.Admit()
	if err != nil {
		t.Fatalf("%s admission: %v", label, err)
	}
	return admitted
}
