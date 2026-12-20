//go:build !linux && !darwin

package daemonlaunch

import (
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Configure(_ *exec.Cmd) error {
	return protocol.ErrConfiguration
}
