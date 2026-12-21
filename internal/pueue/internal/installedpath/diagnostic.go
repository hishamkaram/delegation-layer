package installedpath

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

// The caller names the selected/recorded executable boundary. Do not infer
// executable roles from arbitrary filesystem errors elsewhere in recovery.
func Fact(role, path string, cause error) error {
	return supervisorExecutableObservationFact(role, path, cause, cause)
}

func CanonicalRole(role, path string) (string, error) {
	observation := Observe(path)
	return observation.Path, supervisorExecutableObservationFact(role, path, observation.Cause, observation.Err)
}

func supervisorExecutableObservationFact(role, path string, observation, cause error) error {
	if cause == nil {
		return nil
	}
	reason := "installation_unusable"
	if task.RecordAbsent(observation) {
		reason = "installation_missing"
	}
	return &controlfact.ControlFactError{ResourceKind: "supervisor", ResourceID: role, FactKind: "executable", Name: path, ReasonCode: reason, NextAction: "repair_installation", Cause: cause}
}
