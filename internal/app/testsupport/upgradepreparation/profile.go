package upgradepreparation

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrfacts"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrun"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
)

// Preparation is the part of an admitted preparation that must
// not change when only the output predicate is upgraded.
type Preparation struct {
	plan             execution.Plan
	effective        []byte
	writableRoots    []string
	preflight        string
	inspectionDigest string
	predicate        predicateref.PredicateRef
}

// Differences names the components that differ. Values stay
// out of failure output: the plan and effective configuration carry the launch
// environment and host paths.
func Differences(a, b Preparation) []string {
	var names []string
	for _, component := range []struct {
		name string
		same bool
	}{
		{"plan", reflect.DeepEqual(a.plan, b.plan)},
		{"effective configuration", bytes.Equal(a.effective, b.effective)},
		{"writable roots", slices.Equal(a.writableRoots, b.writableRoots)},
		{"runtime preflight", a.preflight == b.preflight},
		{"inspection digest", a.inspectionDigest == b.inspectionDigest},
		{"predicate", a.predicate.Equal(b.predicate)},
	} {
		if !component.same {
			names = append(names, component.name)
		}
	}
	return names
}

func SuccessorRequest(t *testing.T, testCase upgradetarget.Case) taskspec.TaskRecord {
	t.Helper()
	rootID := strings.Repeat("a", 32)
	session, err := testCase.FreshSession(rootID, upgradetarget.PredecessorID)
	if err != nil {
		t.Fatal(err)
	}
	prior := &taskspec.PriorSession{Provider: testCase.Provider, ConversationID: session, PredecessorTaskID: upgradetarget.PredecessorID}
	request, err := admissionrequest.BuildRequest(rootID, strings.Repeat("c", 32), testCase.Provider, supervisorfixturepaths.CanonicalTempDir(t), testCase.RequestedConfig(), []byte("follow-up"), prior)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

// candidateSource is the catalog operation that turns a stored
// predecessor record into the candidate under test.
type candidateSource func(commonprovider.Catalog, taskspec.TaskRecord, metarecord.MetaRecord, []string) (providercandidate.ProfileCandidate, error)

// prepareProduction prepares request from a record stored
// under reference, through the unmodified production catalog.
func prepareProduction(t *testing.T, testCase upgradetarget.Case, request taskspec.TaskRecord, reference predicateref.PredicateRef, prepare candidateSource, environment []string) Preparation {
	t.Helper()
	catalog := nativecatalog.New()
	candidate, err := prepare(catalog, request, StoredRecord(t, catalog, testCase, request, reference, environment), environment)
	if err != nil {
		t.Fatalf("stored-predicate candidate under %+v: %v", reference, err)
	}
	return Project(t, candidate, Admit(t, testCase, candidate))
}

// StoredRecord is the record a task admitted under reference
// persisted. OpenCode references are historical run records; the other
// providers' fresh admission is the launch contract their sources recorded.
func StoredRecord(t *testing.T, catalog commonprovider.Catalog, testCase upgradetarget.Case, request taskspec.TaskRecord, reference predicateref.PredicateRef, environment []string) metarecord.MetaRecord {
	t.Helper()
	if testCase.Provider == upgradetarget.OpenCode {
		return tasktaskmeta.NewMeta(request, recordedrun.Profile(t, catalog, request, testCase.Revision, reference, environment), supervisorref.SupervisorRef{}, "/runner", metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	}
	fresh, err := catalog.Candidate(request, environment)
	if err != nil {
		t.Fatalf("current candidate: %v", err)
	}
	seed := tasktaskmeta.NewMeta(request, Admit(t, testCase, fresh), supervisorref.SupervisorRef{}, "/runner", metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	seed.Predicate = reference
	return seed
}

// Project projects an admitted candidate onto the
// components an output-only upgrade must leave unchanged.
func Project(t *testing.T, candidate providercandidate.ProfileCandidate, profile providerprofile.PreparedProfile) Preparation {
	t.Helper()
	_, digest, err := candidate.Inspection.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	effective, err := controlrecord.MarshalCanonical(profile.Effective)
	if err != nil {
		t.Fatal(err)
	}
	plan := profile.Plan
	plan.Predicate = predicateref.PredicateRef{}
	return Preparation{
		plan: plan, effective: effective, writableRoots: profile.WritableRoots,
		preflight: profile.RuntimePreflightSHA256, inspectionDigest: digest, predicate: profile.Plan.Predicate,
	}
}

// Admit finalizes a production candidate. Claude admits its static
// runtime-only contract; CCR has no static admission, so the recorded
// launch-help projection finalizes it exactly as a completed inspection would.
func Admit(t *testing.T, testCase upgradetarget.Case, candidate providercandidate.ProfileCandidate) providerprofile.PreparedProfile {
	t.Helper()
	if testCase.Provider != ccrcontract.Provider {
		profile, err := candidate.Admit()
		if err != nil {
			t.Fatalf("static admission: %v", err)
		}
		return profile
	}
	profile, err := candidate.Finalize(ccrfacts.Encode(t, candidate, testCase.Route), time.Now())
	if err != nil {
		t.Fatalf("CCR finalization: %v", err)
	}
	return profile
}
