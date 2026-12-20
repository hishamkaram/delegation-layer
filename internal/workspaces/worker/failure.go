package worker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func WriteFailureDiagnostic(store *taskdir.Store, operation *workspaceoperation.Operation, cause error) (artifactcontract.Artifact, error) {
	directory := workspaceoperation.ScratchPath(store.Root, operation.Request().OperationID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return artifactcontract.Artifact{}, err
	}
	writer, err := newWorkspaceDiagnostic(directory, workspace.FailureDiagnosticName)
	if err != nil {
		return artifactcontract.Artifact{}, err
	}
	_, writeErr := fmt.Fprintln(writer, cause)
	if err = errors.Join(writeErr, writer.Close()); err != nil {
		return artifactcontract.Artifact{}, errors.Join(err, os.Remove(filepath.Join(directory, workspace.FailureDiagnosticName)))
	}
	return writer.Artifact(), nil
}
