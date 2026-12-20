package nativeread

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Spec[P any](register func(*flag.FlagSet, *P) error) command.Spec[P] {
	leaf := command.Leaf[P]
	return command.Spec[P]{Register: register, Name: "native-read", Summary: "Read the closed Native configuration and evidence inventory", Children: []command.Spec[P]{
		leaf("context", "Read selected root and optional project context", ""),
		leaf("workspaces", "Read managed workspace summaries", ""), leaf("workspace", "Read one committed workspace description", ""),
		leaf("checkpoints", "Read committed checkpoint summaries", ""), leaf("checkpoint", "Read one committed checkpoint description", ""),
		leaf("teams", "Read scoped Team summaries", ""), leaf("team", "Read one scoped Team", ""), leaf("team-default", "Read the selected project's Team default", ""),
		leaf("schedules", "Read schedule summaries", ""), leaf("schedule", "Read one schedule definition", ""), leaf("schedule-health", "Read schedule health", ""), leaf("schedule-policy", "Read schedule quota policy", ""), leaf("schedule-history", "Read bounded schedule history", ""), leaf("schedule-execution", "Read occurrence and passive task evidence", ""),
	}}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Root, "root", "", "selected absolute Native state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	fs.StringVar(&a.NativeRead.ExpectedRoot, "expected-root", "", "expected selected Native root guard")
	fs.StringVar(&a.NativeRead.RequestFile, "request", "", "strict Native read request JSON file or - for stdin")
	fs.DurationVar(&a.Connector.ControlTimeout, "control-timeout", commandinput.DefaultConnectorControlTimeout, "finite Native read deadline")
}

func Validate(a commandinput.Values, positional []string) error {
	if err := taskdigest.ValidateSHA256(a.NativeRead.ExpectedRoot); err != nil {
		return err
	}
	if err := command.NoPositional("native-read", positional); err != nil {
		return err
	}
	if err := a.ValidatePaths(); err != nil {
		return err
	}
	path := a.NativeRead.RequestFile
	if path == "" || (path != "-" && !filepath.IsAbs(path)) {
		return errors.New("native-read requires --request ABS or -")
	}
	if a.Connector.ControlTimeout <= 0 || a.Connector.ControlTimeout > commandinput.DefaultConnectorControlTimeout {
		return errors.New("native-read control timeout must be positive and at most 30s")
	}
	return nil
}
