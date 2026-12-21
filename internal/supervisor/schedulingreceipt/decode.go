package schedulingreceipt

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Decode(data []byte, binding supervisorref.SupervisorRef) (pueue.SubmissionAuthorization, bool, error) {
	var fields map[string]json.RawMessage
	if err := controlrecord.DecodeStrict(data, &fields); err != nil {
		return pueue.SubmissionAuthorization{}, false, err
	}
	if err := validatePrivateOrdinarySchedulingFields(fields); err != nil {
		return pueue.SubmissionAuthorization{}, false, err
	}
	var schemaVersion int
	if err := json.Unmarshal(fields["schema_version"], &schemaVersion); err != nil {
		return pueue.SubmissionAuthorization{}, false, err
	}
	if schemaVersion != task.SchemaVersion {
		return pueue.SubmissionAuthorization{}, false, taskfault.ErrUnsupportedSchema
	}
	var revision string
	if err := json.Unmarshal(fields["revision"], &revision); err != nil {
		return pueue.SubmissionAuthorization{}, false, err
	}
	switch revision {
	case legacyRevision:
		recorded, err := decodeLegacyPrivateOrdinaryScheduling(fields)
		return pueue.SubmissionAuthorization{}, recorded, err
	case daemonRevision:
		recorded, err := decodeDaemonPrivateOrdinaryScheduling(fields)
		return pueue.SubmissionAuthorization{}, recorded, err
	case capabilitylessRevision:
		recorded, err := decodeCapabilitylessPrivateOrdinaryScheduling(fields, binding)
		return pueue.SubmissionAuthorization{}, recorded, err
	case Revision:
		return decodeCurrentPrivateOrdinaryScheduling(fields, binding)
	default:
		return pueue.SubmissionAuthorization{}, false, fmt.Errorf("unsupported private ordinary scheduling revision %q", revision)
	}
}

func validatePrivateOrdinarySchedulingFields(fields map[string]json.RawMessage) error {
	for field := range fields {
		switch field {
		case "schema_version", "revision", "supervisor", "config_digest", "staged_launch":
		default:
			return fmt.Errorf("unknown private ordinary scheduling field %q", field)
		}
	}
	if len(fields["schema_version"]) == 0 || len(fields["revision"]) == 0 {
		return task.ErrEvidenceFault
	}
	return nil
}

func decodeLegacyPrivateOrdinaryScheduling(fields map[string]json.RawMessage) (bool, error) {
	configDigest, err := privateOrdinarySchedulingString(fields, "config_digest")
	if err != nil || len(fields["supervisor"]) != 0 || len(fields["staged_launch"]) != 0 || taskdigest.ValidateSHA256(configDigest) != nil {
		return false, task.ErrEvidenceFault
	}
	return false, nil
}

func decodeDaemonPrivateOrdinaryScheduling(fields map[string]json.RawMessage) (bool, error) {
	configDigest, err := privateOrdinarySchedulingString(fields, "config_digest")
	if err != nil || configDigest != "" || len(fields["supervisor"]) == 0 || len(fields["staged_launch"]) != 0 {
		return false, task.ErrEvidenceFault
	}
	var daemon legacyDaemon
	if err := controlrecord.DecodeStrict(fields["supervisor"], &daemon); err != nil {
		return false, err
	}
	if err := validatePrivateOrdinarySchedulingDaemon(daemon); err != nil {
		return false, err
	}
	// v2 did not bind the client provenance, so even a complete daemon record
	// is stale for the full-generation contract.
	return false, nil
}

func privateOrdinarySchedulingString(fields map[string]json.RawMessage, field string) (string, error) {
	data := fields[field]
	if len(data) == 0 {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return "", err
	}
	return value, nil
}

func validatePrivateOrdinarySchedulingDaemon(daemon legacyDaemon) error {
	if !canonicalAbsolutePath(daemon.Executable) || taskdigest.ValidateSHA256(daemon.SHA256) != nil {
		return task.ErrEvidenceFault
	}
	logical := []string{daemon.ConfigPath, daemon.ConfigDigest, daemon.ResolvedConfigSHA256, daemon.Endpoint}
	present := 0
	for _, value := range logical {
		if value != "" {
			present++
		}
	}
	if present == 0 {
		return nil
	}
	if present != len(logical) || !canonicalAbsolutePath(daemon.ConfigPath) {
		return task.ErrEvidenceFault
	}
	if taskdigest.ValidateSHA256(daemon.ConfigDigest) != nil || taskdigest.ValidateSHA256(daemon.ResolvedConfigSHA256) != nil {
		return task.ErrEvidenceFault
	}
	if !strings.HasPrefix(daemon.Endpoint, "unix:") || !canonicalAbsolutePath(strings.TrimPrefix(daemon.Endpoint, "unix:")) {
		return task.ErrEvidenceFault
	}
	return nil
}

func canonicalAbsolutePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}

func decodeCapabilitylessPrivateOrdinaryScheduling(fields map[string]json.RawMessage, binding supervisorref.SupervisorRef) (bool, error) {
	_, err := decodePrivateOrdinarySchedulingBinding(fields, binding)
	if err != nil || len(fields["staged_launch"]) != 0 {
		if err == nil {
			err = task.ErrEvidenceFault
		}
		return false, err
	}
	// v3 proves the exact generation and scheduling policy but contains no
	// staged command-surface evidence, so it is a valid stale receipt.
	return false, nil
}

func decodeCurrentPrivateOrdinaryScheduling(fields map[string]json.RawMessage, binding supervisorref.SupervisorRef) (pueue.SubmissionAuthorization, bool, error) {
	recorded, err := decodePrivateOrdinarySchedulingBinding(fields, binding)
	if err != nil || !recorded {
		return pueue.SubmissionAuthorization{}, recorded, err
	}
	if len(fields["staged_launch"]) == 0 {
		return pueue.SubmissionAuthorization{}, false, task.ErrEvidenceFault
	}
	var capability pueue.StagedLaunchCapability
	if err := controlrecord.DecodeStrict(fields["staged_launch"], &capability); err != nil {
		return pueue.SubmissionAuthorization{}, false, err
	}
	if !capability.AddStashed || !capability.EnqueueByID {
		return pueue.SubmissionAuthorization{}, false, task.ErrEvidenceFault
	}
	return pueue.SubmissionAuthorization{StagedLaunchCapability: &capability}, true, nil
}

func decodePrivateOrdinarySchedulingBinding(fields map[string]json.RawMessage, binding supervisorref.SupervisorRef) (bool, error) {
	configDigest, err := privateOrdinarySchedulingString(fields, "config_digest")
	if err != nil || configDigest != "" || len(fields["supervisor"]) == 0 {
		return false, task.ErrEvidenceFault
	}
	var recorded supervisorref.SupervisorRef
	if err := controlrecord.DecodeStrict(fields["supervisor"], &recorded); err != nil {
		return false, err
	}
	if err := ValidateBinding(recorded); err != nil {
		return false, err
	}
	return recorded == binding, nil
}

func ValidateBinding(binding supervisorref.SupervisorRef) error {
	if err := supervisorref.ValidateFreshSupervisorRef(binding); err != nil {
		return err
	}
	if !canonicalAbsolutePath(binding.DaemonExecutable) {
		return task.ErrEvidenceFault
	}
	if binding.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		return nil
	}
	return taskdigest.ValidateSHA256(binding.DaemonSHA256)
}
