package workerlaunch

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
)

func Validate(launch protocol.Launch, rootID string) error {
	resolved, err := installedpath.Canonical(launch.RunnerExecutable)
	if err != nil || resolved != launch.RunnerExecutable {
		return errors.Join(protocol.ErrConfiguration, err)
	}
	if !filepath.IsAbs(launch.RootPath) || filepath.Clean(launch.RootPath) != launch.RootPath {
		return protocol.ErrConfiguration
	}
	if symlinkErr := privatepath.RejectSymlinks(launch.RootPath); symlinkErr != nil {
		return symlinkErr
	}
	info, err := os.Stat(launch.RootPath)
	if err != nil || !info.IsDir() {
		return errors.Join(protocol.ErrConfiguration, err)
	}
	data, err := recordfile.Read(filepath.Join(launch.RootPath, "root.json"), protocol.MaxControlBytes)
	if err != nil {
		return err
	}
	var record rootrecord.RootRecord
	if err := controlrecord.DecodeStrict(data, &record); err != nil {
		return err
	}
	if err := rootrecord.ValidateRootRecord(&record); err != nil {
		return err
	}
	if record.RootID != rootID {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
