package deferredfixture

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type Fixture struct {
	Request    taskspec.TaskRecord
	Definition providerinspection.InspectionDefinition
	Capability string
	Roots      []string
	Pending    providerprofile.PreparedProfile
	Finalized  providerprofile.PreparedProfile
}

func New(t *testing.T) Fixture {
	t.Helper()
	request := profilefixture.Request()
	predicate := predicateref.PredicateRef{
		Adapter: request.Provider,
		Mode:    request.Mode,
		Version: "1",
		SHA256:  taskdigest.ComputeSHA256([]byte(request.Provider + "/" + request.Mode)),
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(
		providercli.CLIInfo{Path: "/bin/provider", SHA256: taskdigest.ComputeSHA256([]byte("provider-binary"))},
		request.CanonicalCwd,
		[]string{"LANG=C"},
		providercontract.RuntimeCapability{VersionArgs: []string{"--version"}, HelpArgs: []string{"--help"}, RequiredFlags: []string{"--provider-test"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(definition)
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{"/runtime"}
	plan := profilefixture.ArtifactPlan(request)
	plan.Executable = definition.Executable
	plan.ExecutableSHA256 = definition.ExecutableSHA256
	plan.Environment = slices.Clone(definition.Environment)
	plan.Predicate = predicate
	effective := deferredAdmissionEffectiveConfig(request, roots)
	pending := providerprofile.PreparedProfile{
		Plan:                   plan,
		RuntimePreflightSHA256: capability,
		Effective:              effectivepolicy.CloneEffectiveConfig(effective),
		WritableRoots:          slices.Clone(roots),
	}
	finalized := providerprofile.Clone(pending)
	finalized.RuntimePreflightSHA256 = ""
	finalized.ObservedVersion = "provider-v1"
	finalized.Plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
		Executable: finalized.Plan.Executable,
		Version:    finalized.ObservedVersion,
		SHA256:     finalized.Plan.ExecutableSHA256,
	}
	return Fixture{
		Request: request, Definition: definition, Capability: capability,
		Roots: roots, Pending: pending, Finalized: finalized,
	}
}

func deferredAdmissionEffectiveConfig(request taskspec.TaskRecord, roots []string) effectivepolicy.EffectiveConfig {
	return effectivepolicy.EffectiveConfig{
		Containment: "read-only",
		Approval:    "never",
		Digest:      taskdigest.ComputeSHA256([]byte("effective-policy")),
		Policy: &effectivepolicy.PolicyDetails{
			ProfileRevision: "runtime-policy-v1",
			RuntimeSHA256:   taskdigest.ComputeSHA256([]byte("provider-runtime")),
			Workspace:       request.CanonicalCwd,
			WritableRoots:   slices.Clone(roots),
			Sources: []effectivepolicy.PolicySourceDigest{{
				Path: "/etc/provider/policy", Kind: "provider-policy", Present: true,
				SHA256: taskdigest.ComputeSHA256([]byte("policy-source")),
			}},
		},
	}
}

func (f Fixture) Candidate(admitProfile, finalizeProfile providerprofile.PreparedProfile) providercandidate.ProfileCandidate {
	definition := f.Definition
	return providercandidate.ProfileCandidate{
		Directory:     f.Request.CanonicalCwd,
		WritableRoots: slices.Clone(f.Roots),
		Inspection:    &definition,
		Admit: func() (providerprofile.PreparedProfile, error) {
			return providerprofile.Clone(admitProfile), nil
		},
		Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
			return providerprofile.Clone(finalizeProfile), nil
		},
	}
}

func Meta(profile providerprofile.PreparedProfile, pending bool) taskmeta.MetaRecord {
	meta := taskmeta.MetaRecord{
		ProviderExecutable:     profile.Plan.Executable,
		ProviderVersion:        profile.ObservedVersion,
		RuntimePreflightSHA256: profile.RuntimePreflightSHA256,
		EffectiveConfig:        effectivepolicy.CloneEffectiveConfig(profile.Effective),
		Containment:            profile.Effective.Containment,
		Approval:               profile.Effective.Approval,
		Environment:            slices.Clone(profile.Plan.Environment),
		EnvironmentRecorded:    true,
		Predicate:              profile.Plan.Predicate,
		InputFiles:             slices.Clone(profile.Plan.InputFiles),
		OutputArtifacts:        slices.Clone(profile.Plan.OutputArtifacts),
		OutputWriterContract:   profile.Plan.OutputWriterContract,
	}
	if pending {
		meta.ProviderVersion = ""
	} else {
		meta.RuntimePreflightSHA256 = ""
	}
	return meta
}
