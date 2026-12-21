//go:build linux

package monitor

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroupread"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cpustat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/memstat"
)

func newNativeObserver() composedObserver {
	cgroups := cgroupread.New(os.DirFS("/"))
	return composedObserver{
		targeted:   true,
		cpu:        cpustat.Read,
		memory:     memstat.Read,
		cgroup:     cgroups.Sample,
		cgroupPath: cgroups.Membership,
	}
}
