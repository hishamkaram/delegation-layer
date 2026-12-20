package recordedrun

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Agent(mode string) string {
	if mode == config.ModeWorkspaceWrite {
		return "build"
	}
	return "plan"
}

// NativeV2Revision is the run dialect the seed matrix admitted before
// ACP; providernative.NativeProfileRevision is the released run dialect.
const NativeV2Revision = "opencode-native-v2"

// Revisions are the historical run dialects a stored OpenCode task
// can record, the seed matrix's first.
func Revisions() []string {
	return []string{NativeV2Revision, providernative.NativeProfileRevision}
}

// Profile admits request from the record a native run
// task persisted under revision and source. The record is coherent before the
// production reconstruction runs: the run profile revision with its recorded
// approval, the recorded environment and writable roots, the source predicate,
// and the run dialect's own runtime capability. Callers persist only the
// returned admitted profile, through tasktaskmeta.NewMeta.
func Profile(t *testing.T, catalog commonprovider.Catalog, request taskspec.TaskRecord, revision string, source predicateref.PredicateRef, environment []string) providerprofile.PreparedProfile {
	t.Helper()
	// Every native dialect projects the same environment and writable roots,
	// so the host candidate supplies the inputs the historical task recorded.
	host, err := catalog.Candidate(request, environment)
	if err != nil {
		t.Fatalf("host candidate: %v", err)
	}
	approval := Agent(request.Mode)
	if request.Mode == config.ModeWorkspaceWrite {
		approval += ":auto"
	}
	effective, err := providernative.NativeEffectiveConfigForRevision(request, host.WritableRoots, host.Inspection.ExecutableSHA256, approval, revision)
	if err != nil {
		t.Fatal(err)
	}
	record := metarecord.MetaRecord{EffectiveConfig: effective, Environment: slices.Clone(host.Inspection.Environment), EnvironmentRecorded: true, Predicate: source}
	// A record without a capability digest is not statically admissible; its
	// candidate exposes the run inspection whose digest the task recorded.
	inspection, err := catalog.ExistingCandidate(request, record, environment)
	if err != nil {
		t.Fatalf("historical run inspection: %v", err)
	}
	if record.RuntimePreflightSHA256, err = providerinspection.RuntimeCapabilityDigest(*inspection.Inspection); err != nil {
		t.Fatal(err)
	}
	existing, err := catalog.ExistingCandidate(request, record, environment)
	if err != nil {
		t.Fatalf("historical run candidate: %v", err)
	}
	profile, err := existing.Admit()
	if err != nil {
		t.Fatalf("historical run admission: %v", err)
	}
	requireExactRunReconstruction(t, profile, record)
	return profile
}

// requireExactRunReconstruction requires profile to be the run launch that
// record describes: its revision, predicate, environment, effective
// configuration and runtime capability, observed through a run identity.
func requireExactRunReconstruction(t *testing.T, profile providerprofile.PreparedProfile, record metarecord.MetaRecord) {
	t.Helper()
	if profile.Plan.Arguments[0] != "run" || !profile.Plan.Predicate.Equal(record.Predicate) || profile.Identity == nil || profile.Protocol != nil ||
		profile.Effective.Policy.ProfileRevision != record.EffectiveConfig.Policy.ProfileRevision ||
		profile.RuntimePreflightSHA256 != record.RuntimePreflightSHA256 || !slices.Equal(profile.Plan.Environment, record.Environment) ||
		!effectivepolicy.CompareEffectiveConfigs(profile.Effective, record.EffectiveConfig) {
		t.Fatalf("historical record did not reconstruct exactly: argv=%q predicate=%+v", profile.Plan.Arguments, profile.Plan.Predicate)
	}
}
