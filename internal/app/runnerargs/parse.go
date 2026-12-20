package runnerargs

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type Values struct {
	Root               string
	TaskID             string
	JSON               bool
	Inspection         bool
	WorkspaceOperation bool
	Supervised         bool
	Guardian           bool
	QueueMaintenance   bool
	LifetimeChild      bool
	LifetimeFD         int
	TerminalEvent      bool
	PueueID            int64
	ExitCode           string
}

func Parse(args []string) (Values, error) {
	parsed := Values{LifetimeFD: -1}
	fs := newRunnerFlagSet(&parsed)
	ordered, err := orderRunnerFlags(fs, args)
	if err != nil {
		return Values{}, err
	}
	if err = fs.Parse(ordered); err != nil {
		return Values{}, err
	}
	return validateRunnerArguments(parsed, fs.Args())
}

func newRunnerFlagSet(parsed *Values) *flag.FlagSet {
	fs := flag.NewFlagSet("delegate-run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&parsed.Root, "root", "", "absolute state root")
	fs.BoolVar(&parsed.JSON, "json", false, "emit versioned JSON")
	fs.BoolVar(&parsed.Inspection, "inspection", false, "run the saved internal inspection operation")
	fs.BoolVar(&parsed.WorkspaceOperation, "workspace-operation", false, "run the saved internal workspace operation")
	fs.BoolVar(&parsed.Supervised, "supervised", false, "consume a saved supervisor receipt")
	fs.BoolVar(&parsed.Guardian, "guardian", false, "own the saved task process lifetime")
	fs.BoolVar(&parsed.QueueMaintenance, "queue-maintenance", false, "own requested private queue maintenance")
	fs.BoolVar(&parsed.LifetimeChild, "lifetime-child", false, "run behind the saved task guardian")
	fs.IntVar(&parsed.LifetimeFD, "lifetime-fd", -1, "private guardian control descriptor")
	fs.BoolVar(&parsed.TerminalEvent, "terminal-event", false, "record one private supervisor terminal event")
	fs.Int64Var(&parsed.PueueID, "pueue-id", -1, "private supervisor numeric task ID")
	fs.StringVar(&parsed.ExitCode, "exit-code", "", "private supervisor terminal exit code")
	return fs
}

func validateRunnerArguments(parsed Values, positional []string) (Values, error) {
	if parsed.Root == "" || !filepath.IsAbs(parsed.Root) || filepath.Clean(parsed.Root) != parsed.Root {
		return Values{}, errors.New("delegate-run requires a clean absolute --root")
	}
	if parsed.TerminalEvent {
		if runnerTerminalEventHasUnexpectedArguments(parsed, positional) {
			return Values{}, errors.New("delegate-run terminal event requires --root, --pueue-id and --exit-code only")
		}
		return parsed, nil
	}
	if parsed.QueueMaintenance {
		if runnerQueueMaintenanceHasUnexpectedArguments(parsed, positional) {
			return Values{}, errors.New("delegate-run queue maintenance requires --root only")
		}
		return parsed, nil
	}
	if len(positional) != 1 {
		return Values{}, errors.New("delegate-run requires exactly one task ID")
	}
	parsed.TaskID = positional[0]
	if err := recordid.ValidateTaskID(parsed.TaskID); err != nil {
		return Values{}, err
	}
	if err := validateRunnerModes(parsed); err != nil {
		return Values{}, err
	}
	return parsed, nil
}

func runnerTerminalEventHasUnexpectedArguments(parsed Values, positional []string) bool {
	if parsed.Inspection || parsed.WorkspaceOperation || parsed.Supervised || parsed.Guardian || parsed.QueueMaintenance || parsed.LifetimeChild {
		return true
	}
	if parsed.LifetimeFD != -1 || parsed.JSON || len(positional) != 0 {
		return true
	}
	return parsed.PueueID < 0 || parsed.ExitCode == ""
}

func runnerQueueMaintenanceHasUnexpectedArguments(parsed Values, positional []string) bool {
	if parsed.Inspection || parsed.WorkspaceOperation || parsed.Supervised || parsed.Guardian || parsed.TerminalEvent || parsed.LifetimeChild {
		return true
	}
	return parsed.LifetimeFD != -1 || parsed.JSON || parsed.PueueID >= 0 || parsed.ExitCode != "" || len(positional) != 0
}

func validateRunnerModes(parsed Values) error {
	if parsed.WorkspaceOperation && (parsed.Inspection || !parsed.Supervised) {
		return errors.New("delegate-run workspace operation requires its own supervised mode")
	}
	if parsed.Guardian && parsed.LifetimeChild {
		return errors.New("delegate-run guardian and lifetime child modes are mutually exclusive")
	}
	if (parsed.Guardian || parsed.LifetimeChild) && !parsed.Supervised {
		return errors.New("delegate-run lifetime modes require --supervised")
	}
	if parsed.LifetimeChild != (parsed.LifetimeFD >= 3) {
		return errors.New("delegate-run lifetime child requires one private control descriptor")
	}
	return nil
}

func orderRunnerFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	options, positional := make([]string, 0, len(args)), make([]string, 0, 1)
	seen := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		name, _, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		field := fs.Lookup(name)
		if field == nil {
			return nil, fmt.Errorf("unknown flag %q", arg)
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate flag --%s", name)
		}
		seen[name] = true
		options = append(options, arg)
		boolean, isBoolean := field.Value.(interface{ IsBoolFlag() bool })
		if assigned || (isBoolean && boolean.IsBoolFlag()) {
			continue
		}
		i++
		if i == len(args) {
			return nil, fmt.Errorf("missing value for --%s", name)
		}
		options = append(options, args[i])
	}
	options = append(options, "--")
	return append(options, positional...), nil
}
