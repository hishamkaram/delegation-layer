package process

import (
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
)

// ValidateProcessIdentityForHost validates an incarnation before an absence
// observation. Unlike the compatibility readers, it refuses opaque or foreign
// tokens even when the PID is absent. It observes and controls no process.
func ValidateProcessIdentityForHost(ref ProcessRef) error {
	if err := incarnation.Validate(ref.pid, ref.startToken); err != nil {
		return err
	}
	return incarnation.ValidateHost(ref.startToken, runtime.GOOS)
}
