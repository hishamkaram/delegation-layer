package metarecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	RunnerOwnershipManaged = "managed"
	RunnerOwnershipCustom  = "custom"
)

// MetaRecord is stored in meta.json (the immutable prepared execution plan).
type MetaRecord struct {
	SchemaVersion      int                             `json:"schema_version"`
	RootID             string                          `json:"root_id"`
	TaskID             string                          `json:"task_id"`
	SpecSHA256         string                          `json:"spec_sha256"`
	RequestedConfig    taskrequest.TaskConfig          `json:"requested_config"`
	EffectiveConfig    effectivepolicy.EffectiveConfig `json:"effective_config"`
	Containment        string                          `json:"containment"`
	Approval           string                          `json:"approval"`
	ProviderExecutable string                          `json:"provider_executable"`
	ProviderVersion    string                          `json:"provider_version"`
	// RuntimePreflightSHA256 is the capability contract required before launch.
	// A nonempty value explicitly means ProviderVersion has not been observed.
	RuntimePreflightSHA256 string `json:"runtime_preflight_sha256,omitempty"`
	RunnerExecutable       string `json:"runner_executable,omitempty"`
	RunnerOwnership        string `json:"runner_ownership,omitempty"`
	PublisherBuild         string `json:"publisher_build"`
	PublisherVersion       string `json:"publisher_version"`
	// Environment is the adapter's bounded, nonsecret launch environment.
	Environment []string `json:"environment,omitempty"`
	// EnvironmentRecorded distinguishes a newly admitted empty environment from
	// a legacy record that predates persisted launch environments.
	EnvironmentRecorded  bool                         `json:"environment_recorded,omitempty"`
	Predicate            predicateref.PredicateRef    `json:"predicate"`
	SupervisorConfig     supervisorref.SupervisorRef  `json:"supervisor_config"`
	CreatedAt            string                       `json:"created_at"`
	OutputArtifacts      []launchfiles.OutputArtifact `json:"output_artifacts,omitempty"`
	OutputWriterContract string                       `json:"output_writer_contract,omitempty"`
	InputFiles           []launchfiles.InputFile      `json:"input_files,omitempty"`
}

// ValidateMetaRecord validates a meta.json record.
func ValidateMetaRecord(r *MetaRecord) error {
	if r == nil {
		return errors.New("nil meta record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: meta.json schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.SpecSHA256); err != nil {
		return fmt.Errorf("meta record spec_sha256: %w", err)
	}
	if err := launchfiles.ValidateCanonicalInputFiles(r.InputFiles); err != nil {
		return fmt.Errorf("meta record input files: %w", err)
	}
	if err := launchfiles.ValidateCanonicalOutputArtifacts(r.OutputArtifacts); err != nil {
		return fmt.Errorf("meta record output artifacts: %w", err)
	}
	if err := launchfiles.ValidateOutputArtifacts(r.OutputArtifacts, r.OutputWriterContract); err != nil {
		return fmt.Errorf("meta record output contract: %w", err)
	}
	if err := launchfiles.ValidateInputOutputBindings(r.InputFiles, r.OutputArtifacts); err != nil {
		return fmt.Errorf("meta record artifact bindings: %w", err)
	}
	return validateMetaConfiguration(r)
}
