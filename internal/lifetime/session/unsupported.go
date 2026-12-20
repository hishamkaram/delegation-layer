//go:build !linux && !darwin

package session

import (
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// ConfigureIndependentSession is unsupported on platforms without the Unix
// process-session primitive used by Delegate's lifecycle owner.
func ConfigureIndependentSession(*exec.Cmd) error {
	return scopeerr.ErrUnsupported
}
