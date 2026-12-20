package doctor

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
	fs.StringVar(&a.Root, "root", "", "absolute state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
	fs.StringVar(&a.Cwd, "cwd", "", "absolute working directory")
	fs.StringVar(&a.Config.Model, "model", "", "requested model")
	fs.StringVar(&a.Config.Effort, "effort", "", "requested effort")
	fs.StringVar(&a.ReviewTarget, "review-target", "", "Codex review target")
}

func Validate(a *commandinput.Values, fs *flag.FlagSet) error {
	if err := command.NoPositional("doctor", fs.Args()); err != nil {
		return err
	}
	dependent := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "model" || f.Name == "effort" || f.Name == "review-target" {
			dependent = true
		}
	})
	return ValidateValues(a, dependent)
}

// ValidateValues is shared by argv and typed application callers. The
// caller supplies whether model-related values were explicitly requested.
func ValidateValues(a *commandinput.Values, dependent bool) error {
	if a.Root != "" && !filepath.IsAbs(a.Root) {
		return errors.New("doctor --root must be absolute")
	}
	if (a.Provider == "") != (a.Cwd == "") {
		return errors.New("doctor requires --provider and --cwd together")
	}
	if a.Provider == "" && dependent {
		return errors.New("doctor model, effort and review-target require --provider and --cwd")
	}
	if a.Provider != "" {
		if err := config.ValidateProvider(a.Provider); err != nil {
			return err
		}
		if !filepath.IsAbs(a.Cwd) {
			return errors.New("doctor --cwd must be absolute")
		}
		if err := reviewtarget.Apply(a); err != nil {
			return err
		}
	}
	a.Config.Permission = config.ModeReadOnly
	return nil
}

func ValidateTyped(a *commandinput.Values) error {
	dependent := a.Config.Model != "" || a.Config.Effort != "" || a.ReviewTarget != "" || a.Config.ReviewTarget != nil
	return ValidateValues(a, dependent)
}
