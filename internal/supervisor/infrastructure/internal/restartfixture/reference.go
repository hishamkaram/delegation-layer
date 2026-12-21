package restartfixture

import (
	"strings"

	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func Reference() infrarestart.RuntimeRestartReference {
	return infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{Sequence: 7, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64)}}
}
