package callbackrecovery

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
)

// SwitchInstallation selects the replacement callback before removing the
// old pair. The old runner is separate and may still serve the live daemon.
func SwitchInstallation(t *testing.T, options *pueue.Options, nextClient, oldClient, oldDaemon string) {
	t.Helper()
	runner := filepath.Join(filepath.Dir(nextClient), "delegate-run")
	execfixture.WriteExecutable(t, runner, "#!/bin/sh\nexit 0\n")
	options.PrivateTerminalEventRunner = runner
	historicalpair.Remove(t, oldClient, oldDaemon)
}
