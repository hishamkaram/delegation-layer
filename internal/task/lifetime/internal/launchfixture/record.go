package launchfixture

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func Launch(sequence uint64, processStart string) lifetimerecord.LifetimeLaunchRecord {
	return lifetimerecord.LifetimeLaunchRecord{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32),
		RegistrationSHA256: strings.Repeat("c", 64), Sequence: sequence, PID: 100 + int(sequence),
		ProcessStart: processStart, PGID: 100 + int(sequence), StartedAt: "2026-01-02T03:04:05Z",
	}
}
