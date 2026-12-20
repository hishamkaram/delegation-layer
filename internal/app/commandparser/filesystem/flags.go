package filesystem

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Spec[P any]() command.Spec[P] {
	leaf := command.Leaf[P]
	return command.Spec[P]{Name: "filesystem", Summary: "Read a selected workspace or automatic system temporary scope", Children: []command.Spec[P]{
		leaf("list", "List one bounded live directory page", ""),
		leaf("read", "Read a bounded regular-file range", ""),
		leaf("inspect", "Inspect one selected entry", ""),
		leaf("git", "Inspect rooted Git structural evidence", ""),
		leaf("scopes", "Observe automatic native temporary scopes", ""),
	}}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Filesystem.RequestFile, "request", "", "strict filesystem selection JSON file or - for stdin")
	fs.DurationVar(&a.Connector.ControlTimeout, "control-timeout", commandinput.DefaultConnectorControlTimeout, "finite filesystem observation deadline")
}

func Validate(a commandinput.Values, positional []string) error {
	if err := command.NoPositional("filesystem", positional); err != nil {
		return err
	}
	if a.Filesystem.RequestFile == "" || (a.Filesystem.RequestFile != "-" && !filepath.IsAbs(a.Filesystem.RequestFile)) {
		return errors.New("filesystem requires --request ABS or -")
	}
	if a.Connector.ControlTimeout <= 0 || a.Connector.ControlTimeout > commandinput.DefaultConnectorControlTimeout {
		return errors.New("filesystem control timeout must be positive and at most 30s")
	}
	if a.PueueConfig != "" || a.Runner != "" {
		return errors.New("filesystem does not accept supervisor or runner overrides")
	}
	return nil
}
