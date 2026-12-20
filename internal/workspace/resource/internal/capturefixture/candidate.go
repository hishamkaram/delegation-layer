package capturefixture

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

func Candidate(workspaceID string, source gitrepocontract.Source, subject usecontract.Subject, operationID string) capturecontract.CaptureCandidate {
	return capturecontract.CaptureCandidate{
		SchemaVersion: task.SchemaVersion, WorkspaceID: workspaceID, OperationID: operationID, Subject: subject,
		BaseOID: source.BaseOID, ObservedHEAD: strings.Repeat("b", 40), TreeOID: strings.Repeat("c", 40),
		SnapshotRef: "refs/delegate/capture-" + operationID, ObjectFormat: source.ObjectFormat,
	}
}
