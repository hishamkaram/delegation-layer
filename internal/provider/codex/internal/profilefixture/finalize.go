package profilefixture

import (
	"slices"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func Finalize(t *testing.T, candidate providercandidate.ProfileCandidate, now time.Time) providerprofile.PreparedProfile {
	t.Helper()
	if candidate.Inspection == nil {
		t.Fatal("profile candidate has no runtime inspection")
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable,
		SHA256:     candidate.Inspection.ExecutableSHA256,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(facts, now)
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

func Meta(profile providerprofile.PreparedProfile) taskmeta.MetaRecord {
	return taskmeta.MetaRecord{
		EffectiveConfig:      effectivepolicy.CloneEffectiveConfig(profile.Effective),
		ProviderExecutable:   profile.Plan.Executable,
		ProviderVersion:      profile.ObservedVersion,
		Environment:          slices.Clone(profile.Plan.Environment),
		Predicate:            profile.Plan.Predicate,
		OutputArtifacts:      slices.Clone(profile.Plan.OutputArtifacts),
		OutputWriterContract: profile.Plan.OutputWriterContract,
	}
}
