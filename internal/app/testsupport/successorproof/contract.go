package successorproof

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrlaunch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/selectorproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Identity(t *testing.T, testCase upgradetarget.Case, session string, request taskspec.TaskRecord, meta metarecord.MetaRecord) {
	t.Helper()
	wantPrior := taskspec.PriorSession{Provider: testCase.Provider, ConversationID: session, PredecessorTaskID: upgradetarget.PredecessorID}
	if request.PriorSession == nil || *request.PriorSession != wantPrior {
		t.Errorf("successor prior session=%+v, want %+v", request.PriorSession, wantPrior)
	}
	if request.Mode != testCase.Mode || request.RequestedConfig.Permission != testCase.Mode {
		t.Errorf("successor permission mode=%q config=%+v, want %q", request.Mode, request.RequestedConfig, testCase.Mode)
	}
	if meta.RuntimePreflightSHA256 == "" || !meta.EnvironmentRecorded {
		t.Errorf("successor lost the recorded native launch contract: preflight=%q recorded=%t", meta.RuntimePreflightSHA256, meta.EnvironmentRecorded)
	}
}

// Launch requires the successor to keep the predecessor's
// exact native launch: session resume, recorded environment, writable roots,
// effective configuration, runtime capability, and the CCR route or modeled
// flag shape.
func Launch(t *testing.T, testCase upgradetarget.Case, session string, predecessor metarecord.MetaRecord, profile providerprofile.PreparedProfile, meta metarecord.MetaRecord) {
	t.Helper()
	arguments := profile.Plan.Arguments
	if index := slices.Index(arguments, testCase.ResumeFlag()); index < 0 || index+1 >= len(arguments) || arguments[index+1] != session {
		t.Errorf("successor does not resume the exact session with %s (%d launch arguments)", testCase.ResumeFlag(), len(arguments))
	}
	if !slices.Equal(profile.Plan.Environment, predecessor.Environment) || !slices.Equal(meta.Environment, predecessor.Environment) {
		t.Errorf("successor environment changed: plan matches=%t (%s), meta matches=%t (%s), predecessor %s", slices.Equal(profile.Plan.Environment, predecessor.Environment), selectorproof.Count(profile.Plan.Environment), slices.Equal(meta.Environment, predecessor.Environment), selectorproof.Count(meta.Environment), selectorproof.Count(predecessor.Environment))
	}
	if !slices.Equal(profile.WritableRoots, predecessor.EffectiveConfig.Policy.WritableRoots) {
		t.Errorf("successor writable roots differ from the predecessor: %s vs %s", selectorproof.Count(profile.WritableRoots), selectorproof.Count(predecessor.EffectiveConfig.Policy.WritableRoots))
	}
	if !effectivepolicy.CompareEffectiveConfigs(meta.EffectiveConfig, predecessor.EffectiveConfig) || !effectivepolicy.CompareEffectiveConfigs(profile.Effective, predecessor.EffectiveConfig) {
		t.Errorf("successor effective configuration changed: meta matches=%t, plan matches=%t", effectivepolicy.CompareEffectiveConfigs(meta.EffectiveConfig, predecessor.EffectiveConfig), effectivepolicy.CompareEffectiveConfigs(profile.Effective, predecessor.EffectiveConfig))
	}
	if meta.RuntimePreflightSHA256 != predecessor.RuntimePreflightSHA256 || meta.ProviderExecutable != predecessor.ProviderExecutable {
		t.Errorf("successor runtime contract changed: preflight matches=%t, executable matches=%t",
			meta.RuntimePreflightSHA256 == predecessor.RuntimePreflightSHA256, meta.ProviderExecutable == predecessor.ProviderExecutable)
	}
	if testCase.Provider == ccrcontract.Provider {
		ccrlaunch.Require(t, testCase.Route, arguments)
	}
}
