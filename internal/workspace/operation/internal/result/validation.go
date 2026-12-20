// Package result validates workspace helper verdicts, diagnostics and artifact sets.
package result

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
)

// Validate checks the result and its artifacts against the immutable operation identity.
func Validate(result contract.OperationResult, kind, operationID, digest string) error {
	if result.SchemaVersion != task.SchemaVersion || result.OperationID != operationID || result.RequestSHA256 != digest || (result.Status != "succeeded" && result.Status != "failed") {
		return taskfault.ErrIdentityMismatch
	}
	if err := validateOperationResultVerdict(result.Status, result.ReasonCode); err != nil {
		return err
	}
	if kind == contract.OperationVerify && result.Status == "succeeded" {
		if result.CommandExit == nil || *result.CommandExit < 0 {
			return taskfault.ErrIdentityMismatch
		}
	} else if result.CommandExit != nil {
		return taskfault.ErrIdentityMismatch
	}
	return validateResultArtifacts(kind, result.Status, result.Artifacts)
}

const operationReasonCodeLimit = 64

func validateOperationResultVerdict(status, reasonCode string) error {
	switch status {
	case "succeeded":
		if reasonCode != "" {
			return taskfault.ErrIdentityMismatch
		}
	case "failed":
		if err := validateOperationReasonCode(reasonCode); err != nil {
			return err
		}
	default:
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// validateOperationReasonCode accepts a bounded machine-readable code instead
// of a closed list so adding a production failure branch does not invalidate
// this durable boundary before its consumers are updated.
func validateOperationReasonCode(reasonCode string) error {
	if len(reasonCode) == 0 || len(reasonCode) > operationReasonCodeLimit || reasonCode[0] < 'a' || reasonCode[0] > 'z' || reasonCode[len(reasonCode)-1] == '_' {
		return taskfault.ErrIdentityMismatch
	}
	for index := 1; index < len(reasonCode); index++ {
		character := reasonCode[index]
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '_' {
			return taskfault.ErrIdentityMismatch
		}
	}
	return nil
}

func validateResultArtifacts(kind, status string, artifacts []artifactcontract.Artifact) error {
	required, optional := operationResultArtifactNames(kind)
	allowed := append(slices.Clone(required), optional...)
	if status == "failed" {
		allowed = append(allowed, contract.FailureDiagnosticName)
	}
	seen := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		if err := validateOperationArtifact(kind, artifact); err != nil {
			return err
		}
		if !slices.Contains(allowed, artifact.Name) || slices.Contains(seen, artifact.Name) {
			return taskfault.ErrIdentityMismatch
		}
		seen = append(seen, artifact.Name)
	}
	if status != "succeeded" {
		return nil
	}
	optionalSeen := 0
	for _, name := range optional {
		if slices.Contains(seen, name) {
			optionalSeen++
		}
	}
	// An optional group is all or nothing; its presence is bound to the
	// recorded candidate where both are joined in the capture receipt.
	if len(seen) != len(required)+optionalSeen || (optionalSeen != 0 && optionalSeen != len(optional)) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateOperationArtifact(kind string, artifact artifactcontract.Artifact) error {
	if err := artifactcontract.ValidateArtifact(artifact); err != nil {
		return err
	}
	if kind == contract.OperationVerify || artifact.Name == contract.FailureDiagnosticName {
		return validateDiagnosticArtifact(artifact)
	}
	if kind == contract.OperationCapture && artifact.Truncated {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateDiagnosticArtifact(artifact artifactcontract.Artifact) error {
	if artifact.Omitted != "" || (artifact.Truncated && artifact.Length != artifactcontract.ArtifactLimit) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func operationResultArtifactNames(kind string) (required, optional []string) {
	switch kind {
	case contract.OperationCapture:
		return capturecontract.CaptureArtifactNames()
	case contract.OperationVerify:
		return []string{"stdout", "stderr"}, nil
	default:
		return nil, nil
	}
}
