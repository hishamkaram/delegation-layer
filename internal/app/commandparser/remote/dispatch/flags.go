package dispatch

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/content"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/dispatchid"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/reviewtarget"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/teamtarget"
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Device, "device", "", "configured SSH destination")
	fs.StringVar(&a.SSHConfig, "ssh-config", "", "explicit SSH configuration file")
	fs.StringVar(&a.RemoteRoot, "remote-root", "", "explicit remote state root")
	fs.StringVar(&a.RemoteCwd, "remote-cwd", "", "prepared remote workspace")
	fs.StringVar(&a.InputManifest, "input-manifest", "", "selected snapshot manifest")
	fs.StringVar(&a.OutputManifest, "output-manifest", "", "selected output paths")
	fs.StringVar(&a.RemoteExecutable, "remote-executable", "", "installed remote Delegate path")
}

func Validate(a *commandinput.Values, positional []string) error {
	if len(positional) != 0 || remoteDispatchLocalOptions(*a) {
		return errors.New("remote dispatch conflicts with local workspace, auto, Team, continuation or supervisor options")
	}
	if err := content.ValidateSources(a.Brief, a.BriefBytes, true); err != nil {
		return err
	}
	if (a.RemoteCwd == "") == (a.InputManifest == "") {
		return errors.New("remote dispatch requires --brief and exactly one of --remote-cwd or --input-manifest")
	}
	if a.RemoteCwd != "" && !filepath.IsAbs(a.RemoteCwd) {
		return errors.New("remote cwd must be absolute on destination")
	}
	if a.RemoteRoot != "" && !filepath.IsAbs(a.RemoteRoot) {
		return errors.New("remote root must be absolute on destination")
	}
	if err := command.Provider(a.Provider); err != nil {
		return err
	}
	if err := config.ValidateMode(a.Config.Permission); err != nil {
		return err
	}
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return err
	}
	if err := reviewtarget.Apply(a); err != nil {
		return err
	}
	return dispatchid.Validate(*a)
}

func remoteDispatchLocalOptions(a commandinput.Values) bool {
	return a.Cwd != "" || a.WorkspaceID != "" || a.Auto || teamtarget.Requested(a) != nil || a.ResumeTask != "" || a.Isolation != "" || a.PueueConfig != "" || a.Runner != ""
}
