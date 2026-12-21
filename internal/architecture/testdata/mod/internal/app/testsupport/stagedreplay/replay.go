package stagedreplay

import (
	"context"

	"example.test/fixture/internal/workspace/operation"
)

func prepareWorkspaceStagedRecovery(op *operation.Operation) {
	_, _ = op.SubmissionPermit(context.Background())
}

func Other(op *operation.Operation) {
	_, _ = op.SubmissionPermit(context.Background()) // want "admission/marker-owner operation.Operation).SubmissionPermit referenced outside its owners: the workspace submission guard is claimed only by the final-consume callback"
}
