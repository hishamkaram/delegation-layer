package gateway

import (
	"github.com/hishamkaram/delegation-layer/internal/app/command"
	gatewayinput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
)

func gatewayAccessSpec[P any]() command.Spec[P] {
	leaf := command.Leaf[P]
	return command.Spec[P]{Name: "access", Summary: "Inspect or explicitly change this profile's filesystem and cwd access", Children: []command.Spec[P]{
		leaf("show", "Read the saved filesystem/cwd access mode and revision", ""),
		leaf("set", "Choose unrestricted account access or explicit workspace restrictions", "MODE"),
		leaf("migrate", "Migrate a saved profile; preserve restrictions unless explicitly adopting unrestricted", ""),
	}}
}

func configureGatewayAccessPath(a *gatewayinput.Arguments, path []string) {
	if a.Action == "access" && len(path) >= 3 {
		a.AccessAction = path[2]
	}
}
