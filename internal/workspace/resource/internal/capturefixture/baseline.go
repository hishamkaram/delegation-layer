package capturefixture

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func Baseline(workspaceID string, source gitrepocontract.Source, reservation usecontract.Reservation, tree string) capturecontract.TurnBaseline {
	return capturecontract.TurnBaseline{
		SchemaVersion: task.SchemaVersion, WorkspaceID: workspaceID, Sequence: reservation.Sequence,
		Subject: reservation.Subject, BaseOID: source.BaseOID, ObservedHEAD: strings.Repeat("b", 40), TreeOID: tree,
		IndexSHA256: journaltest.SHA('d'), ObjectFormat: source.ObjectFormat, Ref: "refs/delegate/baselines/one",
	}
}
