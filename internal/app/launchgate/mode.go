package launchgate

import (
	"errors"
	"io"
	"syscall"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
)

func RunMode(args []string, stderr io.Writer) (int, bool) {
	if len(args) == 0 || args[0] != guardianlaunchgate.LaunchGateMode {
		return 0, false
	}
	if err := guardianlaunchgate.RunLaunchGate(args[1:], syscall.Exec); err != nil {
		return commandoutput.CLIError(stderr, errors.New("task lifetime launch unavailable"), 1), true
	}
	return 0, true
}
