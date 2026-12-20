package inspectionfixture

import (
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli"
)

type helperOutput struct {
	SchemaVersion int    `json:"schema_version"`
	Sentinel      string `json:"sentinel"`
	Eligible      bool   `json:"eligible"`
}

type fixtureFacts struct {
	Eligible bool `json:"eligible"`
}

type effectiveBinding struct {
	BaseDigest         string          `json:"base_digest"`
	DefinitionSHA256   string          `json:"definition_sha256"`
	HelperConfigSHA256 string          `json:"helper_config_sha256"`
	Facts              json.RawMessage `json:"facts"`
}

// NewDependencies composes the finite provider with the native inspection
// candidate. The existing harnesscli profile factory remains the source of the
// ordinary finite provider plan and predicate.
func NewDependencies() app.Dependencies { return NewDependenciesForExecutable("") }

// NewDependenciesForExecutable composes an installed acceptance wrapper. The
// supervisor event recorder is intentionally disabled here: inspection fixture
// wrappers have no recorder lifecycle of their own, and the pueue/execution
// callbacks must not retain an unjoined recorder after this function returns.
func NewDependenciesForExecutable(executable string) app.Dependencies {
	main := harnesscli.NewMain(executable)
	deps := main.Dependencies()
	prepare := deps.PrepareProfile
	inspectionPath := filepath.Join(filepath.Dir(main.ConfigPath()), ConfigName)
	// The fixture owns its launch environment through the ordinary finite
	// profile; the caller's selected environment must not replace it.
	deps.PrepareCandidate = func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
		if prepare == nil {
			return providercandidate.ProfileCandidate{}, providercontract.ErrProfileUnavailable
		}
		profile, err := prepare(request)
		if err != nil {
			return providercandidate.ProfileCandidate{}, err
		}
		return prepareInspectionCandidate(request, profile, inspectionPath)
	}
	deps.SupervisorOptions.Observer = nil
	deps.ExecutionHooks = execution.Hooks{}
	return deps
}

func prepareInspectionCandidate(request taskspec.TaskRecord, profile providerprofile.PreparedProfile, inspectionPath string) (providercandidate.ProfileCandidate, error) {
	if err := profile.Validate(request); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	loaded, err := loadConfig(inspectionPath)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	helper, err := loadHelperConfig(loaded.Config.HelperConfig)
	if err != nil || helper.SHA256 != loaded.Config.HelperConfigSHA256 {
		return providercandidate.ProfileCandidate{}, ErrInvalidConfig
	}
	sentinel, err := readCanonicalRegular(helper.Config.SentinelPath, maxSentinelBytes)
	if err != nil {
		return providercandidate.ProfileCandidate{}, ErrInvalidHelper
	}
	sentinelSHA256 := taskdigest.ComputeSHA256(sentinel)
	clear(sentinel)

	definition := providerinspection.InspectionDefinition{
		Revision:    HelperRevision,
		Executable:  loaded.Config.HelperExecutable,
		Arguments:   []string{loaded.Config.HelperConfig},
		Directory:   profile.Plan.Directory,
		Environment: slices.Clone(loaded.Config.Environment),
		OutputLimit: inspectionOutputLimit,
	}
	definition.Project = func(native []byte) (json.RawMessage, error) {
		return projectHelper(native, sentinelSHA256, helper.Config.Eligible)
	}
	snapshot, definitionSHA256, err := definition.Snapshot()
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	base := clonePreparedProfile(profile)
	return providercandidate.ProfileCandidate{
		Directory:     base.Plan.Directory,
		WritableRoots: slices.Clone(base.WritableRoots),
		Inspection:    &snapshot,
		Finalize: func(facts json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			canonical, err := canonicalFacts(facts)
			if err != nil {
				return providerprofile.PreparedProfile{}, err
			}
			binding := effectiveBinding{
				BaseDigest:         base.Effective.Digest,
				DefinitionSHA256:   definitionSHA256,
				HelperConfigSHA256: loaded.Config.HelperConfigSHA256,
				Facts:              canonical,
			}
			bindingBytes, err := controlrecord.MarshalCanonical(binding)
			if err != nil {
				return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
			}
			prepared := clonePreparedProfile(base)
			prepared.Effective.Digest = taskdigest.ComputeSHA256(bindingBytes)
			if err = prepared.Validate(request); err != nil {
				return providerprofile.PreparedProfile{}, err
			}
			return prepared, nil
		},
	}, nil
}

func projectHelper(native []byte, sentinelSHA256 string, eligible bool) (json.RawMessage, error) {
	if len(native) == 0 || int64(len(native)) > inspectionOutputLimit {
		return nil, ErrHelperOutput
	}
	var output helperOutput
	if err := controlrecord.DecodeStrict(native, &output); err != nil || output.SchemaVersion != SchemaVersion || !eligible || !output.Eligible || taskdigest.ComputeSHA256([]byte(output.Sentinel)) != sentinelSHA256 {
		return nil, ErrHelperOutput
	}
	return controlrecord.MarshalCanonical(fixtureFacts{Eligible: true})
}

func canonicalFacts(facts []byte) (json.RawMessage, error) {
	if len(facts) == 0 || int64(len(facts)) > 4<<10 {
		return nil, providercontract.ErrProfileUnavailable
	}
	var decoded fixtureFacts
	if err := controlrecord.DecodeStrict(facts, &decoded); err != nil || !decoded.Eligible {
		return nil, providercontract.ErrProfileUnavailable
	}
	canonical, err := controlrecord.MarshalCanonical(decoded)
	if err != nil {
		return nil, providercontract.ErrProfileUnavailable
	}
	return canonical, nil
}

func clonePreparedProfile(profile providerprofile.PreparedProfile) providerprofile.PreparedProfile {
	clone := profile
	clone.Plan.Arguments = slices.Clone(profile.Plan.Arguments)
	clone.Plan.Environment = slices.Clone(profile.Plan.Environment)
	clone.Plan.InputFiles = slices.Clone(profile.Plan.InputFiles)
	clone.Plan.OutputArtifacts = slices.Clone(profile.Plan.OutputArtifacts)
	clone.WritableRoots = slices.Clone(profile.WritableRoots)
	clone.Effective = effectivepolicy.CloneEffectiveConfig(profile.Effective)
	return clone
}

// Run is the installed delegate wrapper entry point.
func Run(args []string, stdout, stderr io.Writer) int {
	return app.Run(args, stdout, stderr, NewDependencies())
}

// RunRunner is the copied delegate-run wrapper entry point.
func RunRunner(args []string, stdout, stderr io.Writer) int {
	return app.RunRunner(args, stdout, stderr, NewDependencies())
}
