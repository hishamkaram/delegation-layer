// Package upgrade validates the public CLI and distribution handoff.
package upgrade

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	u := &a.Upgrade
	fs.StringVar(&a.Root, "root", "", "absolute state root")
	fs.BoolVar(&a.JSON, "json", false, "emit JSON")
	fs.BoolVar(&u.Status, "status", false, "inspect the upgrade without changing anything")
	fs.BoolVar(&u.Ask, "ask", false, "show task counts and prompt before pausing work")
	fs.BoolVar(&u.Continue, "continue", false, "continue a pending manual upgrade once work is clear")
	fs.Func("tasks", "task policy for this upgrade (cancel, wait, manual, ask)", choice(&u.Tasks))
	fs.BoolVar(&u.KeepTasks, "keep-tasks", false, "installer: let tasks finish where the policy would cancel them")
	fs.Func("set-default", "save the task policy without starting an upgrade", choice(&u.SetDefault))
	fs.StringVar(&u.Archive, "archive", "", "installer distribution archive")
	fs.StringVar(&u.SHA256, "archive-sha256", "", "installer archive SHA-256")
	fs.StringVar(&u.InstallDir, "install-dir", "", "installer destination")
	fs.StringVar(&u.Channel, "channel", "", "installer channel")
	fs.StringVar(&u.Node, "node", "", "absolute npm runtime executable")
	fs.StringVar(&u.Source, "source", "", "stable Homebrew or npm launcher")
	fs.StringVar(&u.DiscardOffer, "discard-offer", "", "withdraw this exact offer before preparation")
	fs.StringVar(&u.Login, "recover-login", "", "continue only the recorded login operation")
}

func choice(dest *string) func(string) error {
	return func(value string) error {
		if *dest != "" || !policy.Tasks(value).Valid() {
			return policy.ErrChoice
		}
		*dest = value
		return nil
	}
}

func Validate(a commandinput.Values, fs *flag.FlagSet) error {
	if err := command.NoPositional("upgrade", fs.Args()); err != nil {
		return err
	}
	if err := explicitFlags(fs); err != nil {
		return err
	}
	if a.Root != "" && !filepath.IsAbs(a.Root) || a.Runner != "" || a.PueueConfig != "" {
		return errors.New("upgrade accepts an absolute root and the installed runner and supervisor only")
	}
	u := a.Upgrade
	selectors := 0
	for _, selected := range []bool{u.Status, u.Ask, u.Tasks != "", u.KeepTasks, u.SetDefault != "", u.Continue, u.Login != "", u.DiscardOffer != ""} {
		if selected {
			selectors++
		}
	}
	if selectors > 1 {
		return errors.New("select only one upgrade action or task policy")
	}
	for _, op := range []string{u.Login, u.DiscardOffer} {
		if op != "" {
			if _, err := infraupgrade.ParseUpgradeOperationID(op); err != nil {
				return errors.New("expected a canonical upgrade operation ID")
			}
		}
	}
	if u.KeepTasks && u.Archive == "" {
		return errors.New("--keep-tasks is part of an installer handoff; use --tasks=wait")
	}
	return validateInstaller(u)
}

// Empty intent flags must never fall through to the destructive default.
func explicitFlags(fs *flag.FlagSet) error {
	var invalid bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "ask", "status", "continue", "keep-tasks":
			invalid = invalid || f.Value.String() != "true"
		case "archive", "archive-sha256", "recover-login", "discard-offer", "source", "node", "install-dir", "channel", "root":
			invalid = invalid || f.Value.String() == ""
		}
	})
	if invalid {
		return errors.New("upgrade needs a nonempty value or an enabled action")
	}
	return nil
}

func validateInstaller(u commandinput.UpgradeOptions) error {
	if u.Archive == "" && u.InstallDir == "" && u.SHA256 == "" && u.Channel == "" && u.Source == "" && u.Node == "" {
		return nil
	}
	if u.Status || u.SetDefault != "" || u.Login != "" || u.DiscardOffer != "" || u.Continue || !filepath.IsAbs(u.Archive) || u.SHA256 == "" || !filepath.IsAbs(u.InstallDir) {
		return errors.New("installer handoff requires the complete archive, checksum and destination")
	}
	return validateSource(u)
}

func validateSource(u commandinput.UpgradeOptions) error {
	if u.Node != "" && (!filepath.IsAbs(u.Node) || u.Channel != "npm") {
		return errors.New("expected the installed npm runtime path")
	}
	switch u.Channel {
	case "npm", "homebrew":
		if filepath.IsAbs(u.Source) {
			return nil
		}
	case "shell":
		if u.Source == "" {
			return nil
		}
	}
	return errors.New("invalid installer channel or launcher")
}
