package installedpath

import (
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ValidateRuntimeClient(saved supervisorref.SupervisorRef, runtimeClient string) error {
	if runtimeClient == "" && legacyref.SavedClient(saved) {
		return fmt.Errorf("%w: legacy managed supervisor requires installed client selection", protocol.ErrBinding)
	}
	selected := runtimeClient
	if selected == "" {
		selected = saved.ClientExecutable
	}
	if legacyref.ClientPath(filepath.Dir(filepath.Dir(saved.ConfigPath)), selected) {
		return fmt.Errorf("%w: historical executable copy is not installed transport", protocol.ErrBinding)
	}
	if runtimeClient != "" && (!filepath.IsAbs(runtimeClient) || filepath.Clean(runtimeClient) != runtimeClient) {
		return fmt.Errorf("%w: installed runtime client path must be canonical and absolute", protocol.ErrConfiguration)
	}
	return nil
}
