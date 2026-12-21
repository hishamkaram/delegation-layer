package callbackedit

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
)

// InstalledCallback edits the one owned callback row, retaining
// every other byte of the managed config. Nonstandard source is never guessed.
func InstalledCallback(data []byte, base, runner string) ([]byte, bool, error) {
	if runner == "" {
		return data, false, nil
	}
	callback, err := terminalcallback.Installed(filepath.Dir(base), runner)
	if err != nil {
		return nil, false, err
	}
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return nil, false, err
	}
	if config.Daemon.Callback != nil && *config.Daemon.Callback == callback {
		return data, false, nil
	}
	source := string(data)
	replacement := "  callback: " + strconv.Quote(callback)
	if config.Daemon.Callback == nil {
		const daemonHeader = "\ndaemon:\n"
		if strings.Count(source, daemonHeader) != 1 {
			return nil, false, fmt.Errorf("%w: managed daemon callback section is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
		}
		source = strings.Replace(source, daemonHeader, daemonHeader+replacement+"\n", 1)
	} else {
		if !terminalcallback.Configured(base, config.Daemon.Callback) {
			return nil, false, fmt.Errorf("%w: private callback is outside the supported terminal protocol", protocol.ErrPrivateSupervisorMigrationRequired)
		}
		previous := "  callback: " + strconv.Quote(*config.Daemon.Callback)
		if strings.Count(source, "\n"+previous+"\n") != 1 {
			return nil, false, fmt.Errorf("%w: managed callback source is unavailable", protocol.ErrPrivateSupervisorMigrationRequired)
		}
		source = strings.Replace(source, "\n"+previous+"\n", "\n"+replacement+"\n", 1)
	}
	if _, err = protocolconfig.ParseConfig([]byte(source)); err != nil {
		return nil, false, err
	}
	return []byte(source), true, nil
}
