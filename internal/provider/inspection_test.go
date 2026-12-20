package provider

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/inspectionfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestCatalogRequiresInspectionBeforeFinalization(t *testing.T) {
	request := profilefixture.Request()
	registration := testRegistration(request.Provider, request.Mode)
	profile := profilefixture.Profile(profilefixture.Plan(request))
	calls := 0
	definition := inspectionfixture.Definition()
	registration.Prepare = func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return providercandidate.ProfileCandidate{
			Directory: request.CanonicalCwd, Inspection: definition,
			Finalize: func(facts json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
				calls++
				if string(facts) != `{"eligible":true}` {
					return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
				}
				return profile, nil
			},
		}, nil
	}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("inspection bypass: %v", err)
	}
	if calls != 0 {
		t.Fatal("compatibility preparation called inspection finalizer")
	}
	candidate, err := catalog.Candidate(request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	definition.Arguments[0] = "mutated"
	definition.Environment[0] = "MUTATED=yes"
	if candidate.Inspection.Arguments[0] != "fixed-argument" || candidate.Inspection.Environment[0] != "LANG=C" {
		t.Fatal("candidate aliases inspection factory storage")
	}
	if _, err = candidate.Finalize(nil, time.Now()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("missing facts accepted: %v", err)
	}
	if _, err = candidate.Finalize(json.RawMessage(`{"eligible":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	profile.Plan.Predicate.Version = "unregistered"
	if _, err = candidate.Finalize(json.RawMessage(`{"eligible":true}`), time.Now()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("inspection accepted an unregistered predicate: %v", err)
	}
	profile.Plan.Predicate = profilefixture.Plan(request).Predicate
	profile.WritableRoots = []string{"/new-writable-root"}
	if _, err = candidate.Finalize(json.RawMessage(`{"eligible":true}`), time.Now()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("inspection expanded placement policy: %v", err)
	}
}
