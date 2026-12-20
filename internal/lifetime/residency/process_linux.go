package residency

import (
	"os"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/systemd"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// RequirePersistentProcess rejects a verified resident placed in a disposable
// systemd login scope. It does not change placement or configure the host.
func RequirePersistentProcess(expected processidentity.ProcessRef) error {
	before, err := processwatch.ObserveProcess(expected.PID())
	if err != nil {
		return err
	}
	same, err := processidentity.SameProcess(before, expected)
	if err != nil {
		return err
	}
	if !same {
		return scopeerr.ErrInvalidRef
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(expected.PID()) + "/cgroup")
	if err != nil {
		return err
	}
	after, err := processwatch.ObserveProcess(expected.PID())
	if err != nil {
		return err
	}
	same, err = processidentity.SameProcess(after, expected)
	if err != nil {
		return err
	}
	if !same {
		return scopeerr.ErrInvalidRef
	}
	return systemd.RequirePersistent(string(data), systemd.RequireLinger)
}
