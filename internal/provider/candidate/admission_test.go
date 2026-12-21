package candidate_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/internal/deferredfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestAdmissionProfileRejectsWrongRuntimeLaunchIdentityWithoutAuthority(t *testing.T) {
	fixture := deferredfixture.New(t)
	cases := []struct {
		name   string
		mutate func(*providerprofile.PreparedProfile)
	}{
		{
			name: "executable",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.Executable = "/opt/other-provider"
			},
		},
		{
			name: "executable digest",
			mutate: func(profile *providerprofile.PreparedProfile) {
				profile.Plan.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("other-provider"))
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			pending := providerprofile.Clone(fixture.Pending)
			testCase.mutate(&pending)
			candidate := fixture.Candidate(pending, fixture.Finalized)
			profile, err := candidate.AdmissionProfile(fixture.Request)
			if !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("wrong runtime launch identity error=%v, want identity mismatch", err)
			}
			if !reflect.DeepEqual(profile, providerprofile.PreparedProfile{}) {
				t.Fatalf("rejected pending profile retained authority: %+v", profile)
			}
		})
	}
}
