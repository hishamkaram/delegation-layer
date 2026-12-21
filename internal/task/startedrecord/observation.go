package startedrecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
)

// ProviderStartedRecord is stored in provider.started.json.
type ProviderStartedRecord struct {
	SchemaVersion      int    `json:"schema_version"`
	RootID             string `json:"root_id"`
	TaskID             string `json:"task_id"`
	SpecSHA256         string `json:"spec_sha256"`
	MetaSHA256         string `json:"meta_sha256"`
	StartedAt          string `json:"started_at"`
	DiagnosticNanos    int64  `json:"diagnostic_nanos"`
	ProviderExecutable string `json:"provider_executable,omitempty"`
	ProviderVersion    string `json:"provider_version,omitempty"`
	ProviderSHA256     string `json:"provider_sha256,omitempty"`
}

// ValidateProviderStartedRecord validates a provider.started.json record.
func ValidateProviderStartedRecord(r *ProviderStartedRecord) error {
	if r == nil {
		return errors.New("nil provider.started.json record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: provider.started.json schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.SpecSHA256); err != nil {
		return fmt.Errorf("provider.started.json spec_sha256: %w", err)
	}
	if err := taskdigest.ValidateSHA256(r.MetaSHA256); err != nil {
		return fmt.Errorf("provider.started.json meta_sha256: %w", err)
	}
	if r.DiagnosticNanos < 0 {
		return errors.New("negative start diagnostic duration")
	}
	if err := launchstamp.ValidateProviderRuntimeEvidenceIdentity(launchstamp.ProviderRuntimeIdentity{Executable: r.ProviderExecutable, Version: r.ProviderVersion, SHA256: r.ProviderSHA256}); err != nil {
		return fmt.Errorf("provider.started runtime identity: %w", err)
	}
	return recordtime.Validate(r.StartedAt)
}
