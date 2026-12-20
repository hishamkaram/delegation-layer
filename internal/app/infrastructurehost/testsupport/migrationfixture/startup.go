package migrationfixture

import (
	"strings"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func Startup(sequence uint64) infrastartup.StartupReference {
	return infrastartup.StartupReference{Sequence: sequence, Epoch: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64)}
}
