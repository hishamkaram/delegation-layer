package dispatch

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/content"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/dispatchid"
	remotedispatch "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/reviewtarget"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/teamtarget"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/workspace"
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.TaskID, "id", "", "task ID")
	fs.BoolVar(&a.Auto, "auto", false, "select the first ready provider")
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
	fs.StringVar(&a.Brief, "brief", "", "brief file")
	fs.StringVar(&a.Cwd, "cwd", "", "absolute working directory")
	fs.StringVar(&a.Config.Permission, "permission", config.DefaultMode, "permission intent")
	fs.StringVar(&a.Config.Budget, "budget", "", "required execution budget: positive duration or unlimited")
	fs.StringVar(&a.Config.NativeTimeout, "native-timeout", "", "optional agy timeout within the task budget")
	fs.StringVar(&a.Config.Model, "model", "", "requested model")
	fs.StringVar(&a.Config.Effort, "effort", "", "requested effort")
	fs.StringVar(&a.ReviewTarget, "review-target", "", "Codex review target: uncommitted, base:BRANCH, or commit:SHA")
	fs.StringVar(&a.ResumeTask, "resume-task", "", "exact predecessor task ID")
	fs.StringVar(&a.Isolation, "isolation", "", "optional workspace isolation: git-worktree")
	fs.StringVar(&a.WorkspaceID, "workspace", "", "retained managed workspace ID")
	fs.StringVar(&a.Base, "base", "", "committed Git base (default: HEAD)")
	fs.StringVar(&a.WorkspaceBudget, "workspace-budget", "", "finite workspace helper budget (default: 5m)")
	teamtarget.Register(fs, a)
}

func Validate(a *commandinput.Values, positional []string) error {
	if err := connector.ValidateDispatch(a); err != nil {
		return err
	}
	if a.Device != "" {
		return remotedispatch.Validate(a, positional)
	}
	if err := workspace.ValidateDispatch(*a); err != nil {
		return err
	}
	if len(positional) != 0 {
		return errors.New("dispatch does not accept positional arguments or raw argv")
	}
	if err := validateDispatchProvider(a); err != nil {
		return err
	}
	if err := content.ValidateSources(a.Brief, a.BriefBytes, true); err != nil {
		return err
	}
	if a.WorkspaceID == "" && !filepath.IsAbs(a.Cwd) {
		return errors.New("dispatch requires --brief FILE and --cwd ABS or --workspace ID")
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

func validateDispatchProvider(a *commandinput.Values) error {
	if err := teamtarget.Validate(*a); err != nil {
		return err
	}
	if a.Auto {
		if a.Provider != "" {
			return errors.New("--auto and --provider cannot be used together")
		}
		return nil
	}
	if a.Provider == "" && teamtarget.Requested(*a) != nil {
		return nil
	}
	return command.Provider(a.Provider)
}
