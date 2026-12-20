package testsupport

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

func NewCheckpointStore(t *testing.T) *taskdir.Store {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

// checkpointIdentity is the immutable request identity used by fixture builders.
type checkpointIdentity interface {
	Request() contract.OperationRequest
	Digest() string
}

func CheckpointBaseRequest(store *taskdir.Store, operationID, kind string, deadline time.Time) contract.OperationRequest {
	return contract.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: operationID, Kind: kind, Subject: SubjectFor('a'),
		Deadline: deadline.UTC().Format(time.RFC3339Nano), WorkerExecutable: "/bin/worker", WorkerSHA256: SHA('d'),
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable: "/fixture/pueue-client", ClientSHA256: SHA('b'), ResolvedConfigSHA256: SHA('c'),
			Endpoint: "unix:/fixture/pueue.sock", ConfigPath: "/fixture/pueue.conf", ConfigDigest: SHA('1'), ObservedVersion: "fixture",
		},
	}
}

func OrdinaryCheckpointRequest(store *taskdir.Store, operationID string, deadline time.Time) contract.OperationRequest {
	request := CheckpointBaseRequest(store, operationID, contract.OperationCheckpoint, deadline)
	request.Checkpoint = &contract.CheckpointSelection{Kind: contract.CheckpointOrdinary, Cwd: "/repo/sub", CwdIdentity: &locationcontract.DirectoryIdentity{Device: 1, Inode: 2}}
	return request
}

func CheckpointPayload(tree, parent, operationID, requestSHA256 string) string {
	return "tree " + tree + "\nparent " + parent +
		"\nauthor Delegate <delegate@localhost> 1761048000 +0000\ncommitter Delegate <delegate@localhost> 1761048000 +0000\n\n" +
		"Delegate checkpoint\n\n" + checkpointcontract.CheckpointTrailer + operationID + "\n" + checkpointcontract.CheckpointRequestTrailer + requestSHA256 + "\n"
}

func CheckpointCandidate(t *testing.T, operation checkpointIdentity) checkpointcontract.CheckpointCandidate {
	t.Helper()
	request := operation.Request()
	ref, err := checkpointcontract.CheckpointRef(request.RootID, request.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	source := gitrepocontract.Source{Root: "/repo", CommonDir: "/repo/.git", GitDir: "/repo/.git", RelativeCwd: "sub", BaseOID: strings.Repeat("a", 40), ObjectFormat: "sha1"}
	head, tree := strings.Repeat("b", 40), strings.Repeat("c", 40)
	return checkpointcontract.CheckpointCandidate{
		SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: operation.Digest(),
		Target:       checkpointcontract.CheckpointTarget{Source: source.WithCommonDirIdentity(locationcontract.DirectoryIdentity{Device: 1, Inode: 2}), CheckoutRoot: "/repo", AdminDir: "/repo/.git"},
		ObservedHEAD: head, IndexSHA256: SHA('e'), TreeOID: tree, CommitOID: strings.Repeat("d", 40), SnapshotRef: ref,
		CommitPayload: CheckpointPayload(tree, head, request.OperationID, operation.Digest()),
	}
}

func CheckpointedReceipt(operation checkpointIdentity, candidate checkpointcontract.CheckpointCandidate) checkpointcontract.CheckpointReceipt {
	return checkpointcontract.CheckpointReceipt{
		SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(),
		Status: checkpointcontract.CheckpointCheckpointed, Candidate: &candidate, TerminationSHA256: SHA('1'), WorkerWaitSHA256: SHA('2'),
	}
}

func RemovalRequest(store *taskdir.Store, operationID string, original checkpointIdentity) contract.OperationRequest {
	request := CheckpointBaseRequest(store, operationID, contract.OperationCheckpointRemove, time.Now().Add(time.Hour))
	request.Subject = usecontract.Subject{Kind: usecontract.SubjectOperation, ID: original.Request().OperationID, SHA256: original.Digest()}
	return request
}
