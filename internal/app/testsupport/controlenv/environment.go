package controlenv

import (
	"strings"

	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

// Snapshot prepares the fixture-owned control snapshot before
// any consumer starts. Finite race-instrumented owners keep diagnostics and
// explicit exit delays, without paying the runtime's default exit delay.
func Snapshot(environment []string) []string {
	raceOptions := RaceOptions(envsnapshot.Value(environment, "GORACE"))
	return append(pueueenv.From(environment), "GORACE="+raceOptions)
}

func RaceOptions(raceOptions string) string {
	if !strings.Contains(raceOptions, "atexit_sleep_ms=") {
		if raceOptions != "" {
			raceOptions += " "
		}
		raceOptions += "atexit_sleep_ms=0"
	}
	return raceOptions
}
