package supervisorroot

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
)

// ConfigPath returns the canonical config path owned by a state root.
func ConfigPath(stateRoot string) string {
	return filepath.Join(stateRoot, privatepath.SupervisorDirectory, "pueue.yml")
}

// IsPrivateConfig reports whether configPath is the state-rooted private
// supervisor config used by the released CLI.
func IsPrivateConfig(stateRoot, configPath string) bool {
	if !filepath.IsAbs(stateRoot) || filepath.Clean(stateRoot) != stateRoot || configPath != ConfigPath(stateRoot) {
		return false
	}
	if isDelegateStateRoot(stateRoot) {
		return true
	}
	// Before the store is initialized, the reserved path is still needed to
	// reject an explicit --pueue-config collision. Once a config exists, only
	// a validated Delegate root may claim it; an existing file under an
	// arbitrary <dir>/.supervisor path is external state.
	_, err := os.Lstat(configPath)
	return errors.Is(err, os.ErrNotExist)
}

func isDelegateStateRoot(stateRoot string) bool {
	data, err := recordfile.Read(filepath.Join(stateRoot, "root.json"), protocol.MaxControlBytes)
	if err != nil {
		return false
	}
	var record rootrecord.RootRecord
	return controlrecord.DecodeStrict(data, &record) == nil && rootrecord.ValidateRootRecord(&record) == nil
}

func ForConfig(configPath string) (string, bool) {
	supervisorDirectory := filepath.Dir(configPath)
	if filepath.Base(supervisorDirectory) != privatepath.SupervisorDirectory {
		return "", false
	}
	stateRoot := filepath.Dir(supervisorDirectory)
	return stateRoot, IsPrivateConfig(stateRoot, configPath)
}
