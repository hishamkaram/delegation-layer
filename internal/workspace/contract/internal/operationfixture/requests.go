package operationfixture

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspace/contract/closure"
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	workspaceuse "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

func RepeatHex(character byte, length int) string { return strings.Repeat(string(character), length) }

// Historical is the historical request shape whose canonical digests
// were recorded before checkpoint kinds existed.
func Historical(kind string) contract.OperationRequest {
	request := contract.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: RepeatHex('1', 32), OperationID: RepeatHex('2', 32), WorkspaceID: RepeatHex('3', 32),
		Kind: kind, Subject: workspaceuse.Subject{Kind: workspaceuse.SubjectOperation, ID: RepeatHex('4', 32), SHA256: RepeatHex('5', 64)},
		Deadline: "2026-10-21T12:00:00Z", WorkerExecutable: "/fixture/delegate", WorkerSHA256: RepeatHex('6', 64),
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable: "/fixture/pueue-client", ClientSHA256: RepeatHex('7', 64), ResolvedConfigSHA256: RepeatHex('8', 64),
			Endpoint: "unix:/fixture/pueue.sock", ConfigPath: "/fixture/pueue.conf", ConfigDigest: RepeatHex('9', 64), ObservedVersion: "fixture",
		},
	}
	switch kind {
	case contract.OperationVerify:
		request.Arguments = []string{"make", "test"}
	case contract.OperationRemove:
		request.Discard = true
	}
	return request
}

func OrdinarySelection() *contract.CheckpointSelection {
	return &contract.CheckpointSelection{Kind: contract.CheckpointOrdinary, Cwd: "/repo/sub", CwdIdentity: &workspacepath.DirectoryIdentity{Device: 1, Inode: 3}}
}

func CheckpointRequest(selection *contract.CheckpointSelection) contract.OperationRequest {
	request := Historical(contract.OperationCheckpoint)
	request.Checkpoint = selection
	if selection != nil && selection.Kind == contract.CheckpointOrdinary {
		request.WorkspaceID = ""
	}
	return request
}

func RemovalRequest() contract.OperationRequest {
	request := Historical(contract.OperationCheckpointRemove)
	request.WorkspaceID = ""
	request.Subject = workspaceuse.Subject{Kind: workspaceuse.SubjectOperation, ID: RepeatHex('2', 32), SHA256: RepeatHex('f', 64)}
	request.OperationID = RepeatHex('a', 32)
	return request
}

func LaunchedClosure() workspaceclosure.ClosureEvidence {
	return workspaceclosure.ClosureEvidence{TerminationSHA256: RepeatHex('1', 64), WorkerWaitSHA256: RepeatHex('2', 64)}
}
