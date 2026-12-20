// Package forget validates the closed inventory of owned references and artifacts to delete.
package forget

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
)

const (
	IntentName  = "forget-intent.json"
	ReceiptName = "forgotten.json"
)

func ValidateIntent(intent forgetcontract.ForgetIntent, workspaceID string) error {
	if !operationproof.Bound(intent.SchemaVersion, intent.WorkspaceID, workspaceID) {
		return taskfault.ErrIdentityMismatch
	}
	deadline, err := time.Parse(time.RFC3339Nano, intent.Deadline)
	if intent.BudgetNanos <= 0 || err != nil || deadline.IsZero() || deadline.UTC().Format(time.RFC3339Nano) != intent.Deadline {
		return taskfault.ErrIdentityMismatch
	}
	if err := operationproof.ValidateIDs(intent.WorkspaceID, intent.OperationID); err != nil {
		return err
	}
	seenRefs := make(map[string]struct{}, len(intent.Refs))
	for _, reference := range intent.Refs {
		if err := ownedrefcontract.ValidateOwnedRef(reference.Ref); err != nil {
			return err
		}
		if _, exists := seenRefs[reference.Ref]; exists {
			return taskfault.ErrIdentityMismatch
		}
		seenRefs[reference.Ref] = struct{}{}
		if err := validateForgetOID(reference.ExpectedOID); err != nil {
			return err
		}
	}
	seenArtifacts := make(map[string]struct{}, len(intent.Artifacts))
	for _, artifact := range intent.Artifacts {
		if err := validateForgetArtifact(artifact); err != nil {
			return err
		}
		key := artifact.OperationID + "\x00" + artifact.Name
		if _, exists := seenArtifacts[key]; exists {
			return taskfault.ErrIdentityMismatch
		}
		seenArtifacts[key] = struct{}{}
	}
	return nil
}

func validateForgetArtifact(artifact forgetcontract.ForgetArtifact) error {
	if err := recordid.ValidateTaskID(artifact.OperationID); err != nil {
		return err
	}
	if err := artifactcontract.ValidateArtifactName(artifact.Name); err != nil {
		return err
	}
	if artifact.Length < 0 || artifact.Length > artifactcontract.ArtifactLimit {
		return taskfault.ErrIdentityMismatch
	}
	return taskdigest.ValidateSHA256(artifact.SHA256)
}

func validateForgetOID(oid string) error {
	switch len(oid) {
	case 40:
		return gitobject.ValidateOID(oid, "sha1")
	case 64:
		return gitobject.ValidateOID(oid, "sha256")
	default:
		return taskfault.ErrIdentityMismatch
	}
}
