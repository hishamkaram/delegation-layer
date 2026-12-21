package recoveryconfig

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ArtifactsPresent(stateRoot string) (bool, error) {
	for _, path := range []string{recoverybinding.ConfigPath(stateRoot), recoverybinding.PendingConfigPath(stateRoot), recoverybinding.PendingRecordPath(stateRoot)} {
		if _, err := os.Lstat(path); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("%w: inspect legacy recovery file: %w", protocol.ErrConfiguration, err)
		}
	}
	return false, nil
}

func ObservationConflict(stateRoot string, aliasPresent bool) (bool, error) {
	if !aliasPresent {
		return ArtifactsPresent(stateRoot)
	}
	for _, path := range []string{recoverybinding.PendingRecordPath(stateRoot), recoverybinding.PendingConfigPath(stateRoot)} {
		if _, err := os.Lstat(path); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("inspect legacy recovery publication: %w", err))
		}
	}
	return false, nil
}
