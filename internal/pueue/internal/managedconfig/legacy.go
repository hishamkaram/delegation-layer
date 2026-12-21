package managedconfig

import (
	"bytes"
	"path/filepath"

	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
)

// LegacyRunner recognizes only the original managed run-directory config.
// An explicit empty runner preserves the absence of a callback.
func LegacyRunner(current []byte, base string) (string, bool, error) {
	config, err := protocolconfig.ParseConfig(current)
	if err != nil {
		return "", false, err
	}
	var runner string
	if config.Daemon.Callback != nil {
		var configured bool
		runner, configured = terminalcallback.Runner(base, config.Daemon.Callback)
		if !configured {
			return "", false, nil
		}
	}
	expected := YAML(base, filepath.Join(base, "run", "pueue.sock"), runner)
	if !bytes.Equal(current, []byte(expected)) {
		return "", false, nil
	}
	return runner, true, nil
}
