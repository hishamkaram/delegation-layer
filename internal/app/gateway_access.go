package app

import "github.com/hishamkaram/delegation-layer/internal/gatewaycommand"

func gatewayAccessSpec() commandSpec {
	return commandSpec{Name: "access", Summary: "Inspect or explicitly change this profile's filesystem and cwd access", Children: []commandSpec{
		leaf("show", "Read the saved filesystem/cwd access mode and revision", ""),
		leaf("set", "Choose unrestricted account access or explicit workspace restrictions", "MODE"),
		leaf("migrate", "Migrate a saved profile; preserve restrictions unless explicitly adopting unrestricted", ""),
	}}
}

func configureGatewayAccessPath(a *gatewaycommand.Arguments, path []string) {
	if a.Action == "access" && len(path) >= 3 {
		a.AccessAction = path[2]
	}
}
