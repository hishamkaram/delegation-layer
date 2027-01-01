package remote

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/device"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/storage"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/route"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Root, "root", "", "origin state root")
	fs.StringVar(&a.RemoteAfter, "after", "", "remote reference cursor")
	fs.StringVar(&a.Device, "device", "", "SSH alias")
	fs.StringVar(&a.SSHConfig, "ssh-config", "", "explicit SSH configuration file")
	fs.StringVar(&a.Provider, "provider", "", "remote provider")
	fs.StringVar(&a.RemoteRoot, "remote-root", "", "remote state root")
	fs.StringVar(&a.RemoteCwd, "remote-cwd", "", "remote workspace")
	fs.StringVar(&a.RemoteExecutable, "remote-executable", "", "installed Delegate")
	fs.StringVar(&a.Fingerprint, "fingerprint", "", "expected host key fingerprint")
	fs.BoolVar(&a.Stdio, "stdio", false, "framed control protocol")
	fs.BoolVar(&a.JSON, "json", false, "machine readable output")
	fs.StringVar(&a.RemoteScope, "scope", "both", "origin, destination or both")
	fs.BoolVar(&a.RemoteApply, "apply", false, "retire selected owned bytes")
	fs.BoolVar(&a.RemoteDryRun, "dry-run", false, "preview retirement")
}

func Validate(a commandinput.Values, positional []string, scopeSet bool) (commandinput.Values, error) {
	if err := storage.Validate(a, scopeSet); err != nil {
		return a, err
	}
	switch a.Command {
	case "remote":
		return validateRemoteSubcommand(a, positional)
	case "devices":
		return device.Validate(a, positional)
	}
	return a, nil
}

func validateRemoteSubcommand(a commandinput.Values, positional []string) (commandinput.Values, error) {
	switch a.RemoteAction {
	case "serve":
		if !a.Stdio || len(positional) != 0 {
			return a, errors.New("remote serve requires --stdio")
		}
	case "reconcile", "usage", "retire":
		if len(positional) != 1 || !strings.HasPrefix(positional[0], "remote:") {
			return a, fmt.Errorf("remote %s requires exactly one task ID in the form remote:ID", a.RemoteAction)
		}
		a.TaskID = positional[0]
		return a, route.ValidateTaskID(a.TaskID)
	case "list":
		if len(positional) != 0 {
			return a, errors.New("remote list takes no positional arguments")
		}
	default:
		return a, fmt.Errorf("unsupported remote action %q", a.RemoteAction)
	}
	return a, nil
}

func ValidateCommand(a *commandinput.Values, fs *flag.FlagSet) error {
	scopeSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "scope" {
			scopeSet = true
		}
	})
	validated, err := Validate(*a, fs.Args(), scopeSet)
	*a = validated
	return err
}
