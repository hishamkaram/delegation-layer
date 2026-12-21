package exitrecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
)

// InvocationState constants.
const (
	InvocationStarted     = "started"
	InvocationStartFailed = "start_failed"
)

// ProviderExitRecord is stored in provider.exit (the seal).
type ProviderExitRecord struct {
	SchemaVersion      int                            `json:"schema_version"`
	RootID             string                         `json:"root_id"`
	TaskID             string                         `json:"task_id"`
	SpecSHA256         string                         `json:"spec_sha256"`
	MetaSHA256         string                         `json:"meta_sha256"`
	InvocationState    string                         `json:"invocation_state"`
	ExitCode           int                            `json:"exit_code"`
	Error              string                         `json:"error"`
	Predicate          predicateref.PredicateRef      `json:"predicate"`
	RawManifest        []rawmanifest.RawManifestEntry `json:"raw_manifest"`
	ManifestSHA256     string                         `json:"manifest_sha256"`
	ClosedAt           string                         `json:"closed_at"`
	ProviderExecutable string                         `json:"provider_executable,omitempty"`
	ProviderVersion    string                         `json:"provider_version,omitempty"`
	ProviderSHA256     string                         `json:"provider_sha256,omitempty"`
}

// ValidateProviderExitRecord validates a provider.exit record.
func ValidateProviderExitRecord(r *ProviderExitRecord) error {
	if r == nil {
		return errors.New("nil provider.exit record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: provider.exit schema version %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.SpecSHA256); err != nil {
		return fmt.Errorf("provider.exit spec_sha256: %w", err)
	}
	if err := taskdigest.ValidateSHA256(r.MetaSHA256); err != nil {
		return fmt.Errorf("provider.exit meta_sha256: %w", err)
	}
	if r.InvocationState != InvocationStarted && r.InvocationState != InvocationStartFailed {
		return fmt.Errorf("%w: invalid invocation state %q", recordfault.ErrInvalidEnum, r.InvocationState)
	}
	if err := taskdigest.ValidateSHA256(r.ManifestSHA256); err != nil {
		return err
	}
	if err := rawmanifest.ValidateRawManifest(r.RawManifest, r.ManifestSHA256); err != nil {
		return err
	}
	if err := predicateref.ValidatePredicateRef(r.Predicate); err != nil {
		return err
	}
	if err := launchstamp.ValidateProviderRuntimeEvidenceIdentity(launchstamp.ProviderRuntimeIdentity{Executable: r.ProviderExecutable, Version: r.ProviderVersion, SHA256: r.ProviderSHA256}); err != nil {
		return fmt.Errorf("provider.exit runtime identity: %w", err)
	}
	return validateExitObservation(r)
}

func validateExitObservation(r *ProviderExitRecord) error {
	if r.ExitCode < -1 || r.ExitCode > 255 {
		return errors.New("exit code must be an observed process exit status")
	}
	if r.InvocationState == InvocationStartFailed && !recordtext.Nonblank(r.Error) {
		return errors.New("start failure requires a captured error")
	}
	return recordtime.Validate(r.ClosedAt)
}
