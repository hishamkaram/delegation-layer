package workerlaunch

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Ordinary(launch protocol.Launch, taskID string) []string {
	runnerArguments := []string{launch.RunnerExecutable}
	if launch.Supervised {
		runnerArguments = append(runnerArguments, "--guardian", "--supervised")
	}
	runnerArguments = append(runnerArguments, "--root", launch.RootPath, taskID)
	return runnerArguments
}

// Inspection is the one owner of the auxiliary worker argv, so
// inspection and workspace-operation guardian modes cannot drift apart.
func Inspection(launch protocol.Launch, identity protocol.InspectionIdentity) []string {
	mode := "--inspection"
	if launch.WorkspaceOperation {
		mode = "--workspace-operation"
	}
	arguments := []string{launch.RunnerExecutable, mode}
	if launch.Supervised {
		arguments = append(arguments, "--guardian", "--supervised")
	}
	return append(arguments, "--root", launch.RootPath, identity.TaskID)
}
