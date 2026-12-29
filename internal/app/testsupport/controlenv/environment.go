package controlenv

import (
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

// Snapshot prepares the fixture-owned control snapshot before
// any consumer starts. Finite race-instrumented owners keep diagnostics and
// explicit exit delays, without paying the runtime's default exit delay.
func Snapshot(environment []string) []string {
	control := pueueenv.From(environment)
	return raceenv.Prepare(append(control, "GORACE="+envsnapshot.Value(environment, "GORACE")))
}
