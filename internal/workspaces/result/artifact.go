package result

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceartifact "github.com/hishamkaram/delegation-layer/internal/taskdir/artifact"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	journalread "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/journal"
)

func ValidateArtifact(ctx context.Context, store *taskdir.Store, operationID string, artifact artifactcontract.Artifact) error {
	return validateArtifact(ctx, store, operationID, artifact, journalread.Acting())
}

// validateArtifact is ValidateArtifact through loaders: report loaders read
// the forget intent that excuses a missing artifact without proving it.
func validateArtifact(ctx context.Context, store *taskdir.Store, operationID string, artifact artifactcontract.Artifact, loaders journalread.Loaders) error {
	if err := artifactcontract.ValidateArtifact(artifact); err != nil {
		return err
	}
	if artifact.Omitted != "" {
		return nil
	}
	err := store.VerifyWorkspaceArtifact(ctx, operationID, artifact.Name, artifact.Length, artifact.SHA256)
	if !workspaceartifact.Absent(err) {
		return err
	}
	return validateIntentionallyForgottenArtifact(ctx, store, operationID, artifact, err, loaders)
}

func validateIntentionallyForgottenArtifact(ctx context.Context, store *taskdir.Store, operationID string, artifact artifactcontract.Artifact, missingErr error, loaders journalread.Loaders) (resultErr error) {
	operation, err := loaders.Operation(ctx, store, operationID)
	if err != nil {
		return errors.Join(missingErr, err)
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	// An ordinary checkpoint or removal has no workspace, so nothing could
	// have forgotten its artifacts: the original missing error stands.
	if operation.Request().WorkspaceID == "" {
		return missingErr
	}
	resource, err := loaders.Resource(ctx, store, operation.Request().WorkspaceID)
	if err != nil {
		return errors.Join(missingErr, err)
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	intent, err := resource.ForgetIntent(ctx)
	if task.RecordAbsent(err) {
		return missingErr
	}
	if err != nil {
		return errors.Join(missingErr, err)
	}
	for _, forgotten := range intent.Artifacts {
		if forgotten.OperationID == operationID && forgotten.Name == artifact.Name && forgotten.Length == artifact.Length && forgotten.SHA256 == artifact.SHA256 {
			return nil
		}
	}
	return missingErr
}
