package retirementobservation

import (
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Presence(present bool) retention.Observation {
	if present {
		return retention.ObservationPresent
	}
	return retention.ObservationAbsent
}

func Bindings(request *taskspec.TaskRecord, facts *retention.Facts) error {
	_, managedBytes, err := remotedata.Classify(request.CanonicalCwd)
	if err != nil {
		return err
	}
	facts.GatewayOrigin = Presence(request.Origin != nil)
	facts.RemoteDependency = Presence(request.Remote != nil || managedBytes)
	facts.WorkspaceBinding = Presence(request.Workspace != nil)
	return nil
}
