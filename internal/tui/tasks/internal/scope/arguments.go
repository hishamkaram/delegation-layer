package scope

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
)

func Defaults(base app.Arguments, path ...string) app.Arguments {
	a := uidefaults.Command(path...)
	a.Root, a.PueueConfig, a.Runner = base.Root, base.PueueConfig, base.Runner
	a.SSHConfig = base.SSHConfig
	return a
}
