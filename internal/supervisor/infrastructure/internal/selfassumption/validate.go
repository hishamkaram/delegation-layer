package selfassumption

import (
	"fmt"
	"os"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Called only after the referenced intent establishes the current boot/root.
// The canonical observer compares native incarnations; record tokens alone are
// never interpreted as proof that a different process may assume this attempt.
func Validate(assumption infrastartup.StartupAssumption, present func(processidentity.ProcessRef) (bool, error)) error {
	if assumption.Process.PID != os.Getpid() || assumption.UID != os.Geteuid() {
		return infraorigin.ErrIdentity
	}
	reference, err := assumption.Process.Reference()
	if err != nil {
		return err
	}
	live, err := present(reference)
	if err != nil {
		return prooferr.Classify(infraorigin.ErrIdentity, fmt.Errorf("observe assuming process: %w", err))
	}
	if !live {
		return fmt.Errorf("%w: assuming process incarnation does not match", infraorigin.ErrIdentity)
	}
	return nil
}
