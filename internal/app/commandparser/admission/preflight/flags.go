package preflight

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/reviewtarget"
	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
	fs.StringVar(&a.Cwd, "cwd", "", "absolute working directory")
	fs.StringVar(&a.Config.Permission, "permission", config.DefaultMode, "permission intent")
	fs.StringVar(&a.Config.Budget, "budget", "", "required execution budget: positive duration or unlimited")
	fs.StringVar(&a.Config.NativeTimeout, "native-timeout", "", "optional provider-native timeout")
	fs.StringVar(&a.Config.Model, "model", "", "requested model")
	fs.StringVar(&a.Config.Effort, "effort", "", "requested effort")
	fs.StringVar(&a.ReviewTarget, "review-target", "", "Codex review target: uncommitted, base:BRANCH, or commit:SHA")
}

func Validate(a *commandinput.Values, positional []string) error {
	if err := command.NoPositional("preflight", positional); err != nil {
		return err
	}
	if err := config.ValidateProvider(a.Provider); err != nil {
		return err
	}
	if !filepath.IsAbs(a.Cwd) {
		return errors.New("preflight requires --cwd ABS")
	}
	if err := config.ValidateMode(a.Config.Permission); err != nil {
		return err
	}
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return err
	}
	return reviewtarget.Apply(a)
}
