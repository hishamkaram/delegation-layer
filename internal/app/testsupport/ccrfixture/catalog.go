package ccrfixture

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrfacts"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Catalog is the production CCR registration with one harness
// substitution, applied to every preparation hook the registration declares. Real CCR admission runs a supervised launch-help inspection
// that needs a live supervisor and runner, neither of which this hermetic
// harness has. The wrapped candidate therefore keeps the registration's own
// predicate selection and Finalize, feeds it the recorded launch-help
// projection, and exposes the result as the static runtime-only admission.
func Catalog(t *testing.T, route bool) commonprovider.Catalog {
	t.Helper()
	registration := ccr.Registration()
	prepare, prepareExisting, prepareSuccessor := registration.Prepare, registration.PrepareExisting, registration.PrepareSuccessor
	registration.Prepare = func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		candidate, err := prepare(request, environment)
		return staticCCRAdmission(t, candidate, err, route)
	}
	registration.PrepareExisting = staticCCRExisting(t, prepareExisting, route)
	if prepareSuccessor != nil {
		registration.PrepareSuccessor = staticCCRExisting(t, prepareSuccessor, route)
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func staticCCRExisting(t *testing.T, prepare providercandidate.PrepareExistingCandidate, route bool) providercandidate.PrepareExistingCandidate {
	t.Helper()
	return func(request taskspec.TaskRecord, meta metarecord.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		candidate, err := prepare(request, meta, environment)
		return staticCCRAdmission(t, candidate, err, route)
	}
}

func staticCCRAdmission(t *testing.T, candidate providercandidate.ProfileCandidate, err error, route bool) (providercandidate.ProfileCandidate, error) {
	t.Helper()
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	probe := candidate.Inspection
	runtimeOnly := providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: probe.Executable, ExecutableSHA256: probe.ExecutableSHA256,
		Directory: probe.Directory, Environment: probe.Environment, OutputLimit: probe.OutputLimit, Runtime: probe.Runtime,
	}
	snapshot, _, err := runtimeOnly.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	facts := ccrfacts.Encode(t, candidate, route)
	finalize := candidate.Finalize
	// A runtime-only inspection has no native projection to refresh, so the
	// provider's refreshed native-facts decision leaves with it.
	candidate.Inspection, candidate.AcceptRefreshedNativeFacts = &snapshot, nil
	candidate.Admit = func() (providerprofile.PreparedProfile, error) {
		profile, finalizeErr := finalize(facts, time.Now())
		// Static admission claims no observed version; the runner's own
		// preflight supplies it before launch.
		profile.RuntimePreflightSHA256, profile.ObservedVersion = capability, ""
		return profile, finalizeErr
	}
	return candidate, nil
}
