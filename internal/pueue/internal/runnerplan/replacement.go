package runnerplan

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/workerlaunch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Index(configPath string, replacements []protocol.RunnerCommandReplacement) (map[int64]protocol.RunnerCommandReplacement, error) {
	byID := make(map[int64]protocol.RunnerCommandReplacement, len(replacements))
	for _, replacement := range replacements {
		if err := validateRunnerCommandReplacement(configPath, replacement); err != nil {
			return nil, err
		}
		if _, duplicate := byID[replacement.NumericID]; duplicate {
			return nil, protocol.ErrConfiguration
		}
		byID[replacement.NumericID] = replacement
	}
	return byID, nil
}

func validateRunnerCommandReplacement(configPath string, replacement protocol.RunnerCommandReplacement) error {
	if replacement.NumericID < 0 || recordid.ValidateRootID(replacement.RootID) != nil || recordid.ValidateTaskID(replacement.TaskID) != nil {
		return protocol.ErrConfiguration
	}
	expectedLabel := "delegate:" + replacement.RootID + ":" + replacement.TaskID
	if replacement.Inspection {
		identity := protocol.InspectionIdentity{RootID: replacement.RootID, TaskID: replacement.TaskID, QueueGroup: replacement.InspectionGroup}
		if err := queueobservation.ValidateInspection(identity); err != nil {
			return err
		}
		expectedLabel = identity.Label()
	} else if replacement.InspectionGroup != "" {
		return protocol.ErrConfiguration
	}
	if !supervisorroot.IsPrivateConfig(replacement.RootPath, configPath) || replacement.Label != expectedLabel {
		return protocol.ErrBinding
	}
	if !validPreviousRunnerPath(replacement.OldRunner) {
		return protocol.ErrConfiguration
	}
	for _, runner := range replacement.PreviousManagedRunners {
		if !validPreviousRunnerPath(runner) {
			return protocol.ErrConfiguration
		}
	}
	return workerlaunch.Validate(protocol.Launch{RunnerExecutable: replacement.NewRunner, RootPath: replacement.RootPath}, replacement.RootID)
}

func validPreviousRunnerPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && strings.IndexByte(path, 0) < 0
}
