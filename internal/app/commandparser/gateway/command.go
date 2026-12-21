package gateway

import (
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	gatewayinput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
)

func Spec[P any](register func(*flag.FlagSet, *P) error) command.Spec[P] {
	leaf := command.Leaf[P]
	return command.Spec[P]{Name: "gateway", Summary: "Connect this Native installation to a trusted Gateway", Register: register, Children: []command.Spec[P]{
		{Name: "connect", Summary: "Enroll this device using browser, headless Device Flow or an unattended token", Operands: "HTTPS_URL"},
		leaf("status", "Read local credentials without claiming online execution readiness", ""),
		gatewayAccessSpec[P](),
		leaf("doctor", "Check local Gateway profile and Native root statically", ""),
		leaf("upgrade", "Preview retained GUI facts, explicitly apply a handoff or resume retained current readiness", ""),
		leaf("repair-context", "Prepare or explicitly confirm a history-preserving native root reconciliation", ""),
		leaf("serve", "Run the saved connector in this foreground process", ""),
		leaf("disconnect", "Stop and uninstall only this profile's connector service; retain credentials and tasks", ""),
		{Name: "service", Summary: "Manage only this profile's per-user connector service", Children: []command.Spec[P]{
			leaf("install", "Install the exact saved profile's service definition", ""),
			leaf("start", "Start its installed service without replacing an active owner", ""),
			leaf("stop", "Request stop and confirm only the connector runtime is inactive", ""),
			leaf("status", "Observe the exact managed service without inferring task closure", ""),
			leaf("uninstall", "Stop and remove its service definition; retain profile and tasks", ""),
		}},
		{Name: "workspace", Summary: "Approve and revise explicit local Gateway workspace roots", Children: []command.Spec[P]{
			leaf("list", "List local approvals and disabled history", ""),
			leaf("allow", "Approve one existing local workspace root", "DIRECTORY"),
			leaf("update", "Revise an alias without retargeting workspace identity", "WORKSPACE_ID"),
			leaf("remove", "Disable one approval and retain its history", "WORKSPACE_ID"),
		}},
	}}
}

func ConfigurePath(a *gatewayinput.Arguments, path []string) {
	a.Action = path[1]
	configureGatewayAccessPath(a, path)
	if len(path) < 3 {
		return
	}
	switch a.Action {
	case "workspace":
		a.WorkspaceAction = path[2]
	case "service":
		a.ServiceAction = path[2]
	}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Root, "root", "", "Advanced explicit Native root; omit for its configured default")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	gatewayinput.RegisterFlags(fs, &a.Gateway)
}

func Validate(a *commandinput.Values, positional []string) error {
	if err := a.ValidatePaths(); err != nil {
		return err
	}
	return a.Gateway.Validate(positional)
}
