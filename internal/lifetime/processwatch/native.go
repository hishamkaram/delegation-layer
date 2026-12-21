package processwatch

import (
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/absence"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/hostprocess"
)

// NativeObservation supplies read-only boot and exact-process facts. The
// storage consumer owns its exclusion and persistence policy. The records and
// observations must refer to the same host and PID namespace.
type NativeObservation struct{}

func (NativeObservation) CurrentBootID() (string, error) { return bootid.Current() }

func (NativeObservation) SameBoot(recorded, current string) bool {
	return bootid.Compare(recorded, current) == bootid.Same
}

func (NativeObservation) ProcessAbsent(pid int, start string) (bool, error) {
	return absence.Observe(pid, start, runtime.GOOS, hostprocess.Live)
}
