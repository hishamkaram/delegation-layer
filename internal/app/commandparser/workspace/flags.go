package workspace

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
)

func ValidateDispatch(a commandinput.Values) error {
	if a.Isolation != "" && a.Isolation != "git-worktree" {
		return errors.New("--isolation must be git-worktree")
	}
	if a.WorkspaceID != "" {
		if err := recordid.ValidateTaskID(a.WorkspaceID); err != nil {
			return err
		}
		if a.Isolation != "" || a.Base != "" || a.Cwd != "" {
			return errors.New("--workspace cannot be combined with --cwd, --base, or --isolation")
		}
	}
	if a.Base != "" && a.Isolation == "" {
		return errors.New("--base requires --isolation git-worktree")
	}
	if a.WorkspaceBudget != "" {
		if a.Isolation == "" && a.WorkspaceID == "" {
			return errors.New("--workspace-budget requires a managed workspace")
		}
		_, err := workspacedispatch.ParseBudget(a.WorkspaceBudget)
		return err
	}
	return nil
}

func Register(fs *flag.FlagSet, a *commandinput.Values, watch *string) {
	fs.StringVar(&a.Root, "root", "", "absolute state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	if a.WorkspaceAction == "list" {
		fs.StringVar(&a.WorkspaceAfter, "after", "", "workspace cursor from a previous page")
		fs.IntVar(&a.WorkspaceLimit, "limit", commandinput.DefaultWorkspacePageSize, "workspace summaries per page")
	}
	if a.WorkspaceAction == "status" {
		fs.StringVar(&a.WorkspaceOperationID, "operation", "", "exact workspace operation ID")
	}
	if a.WorkspaceAction == "exec" || a.WorkspaceAction == "release" || a.WorkspaceAction == "forget" {
		fs.StringVar(&a.WorkspaceBudget, "budget", "", "finite operation budget")
	}
	if a.WorkspaceAction == "release" {
		fs.BoolVar(&a.Discard, "discard", false, "accept loss of uncaptured checkout content")
	}
	if a.WorkspaceAction == "status" {
		fs.StringVar(watch, "watch", "0s", "finite workspace observation bound")
	}
}

func Validate(a *commandinput.Values, positional []string, watch string) error {
	switch a.WorkspaceAction {
	case "list":
		if err := validateWorkspaceListArguments(*a, positional); err != nil {
			return err
		}
	case "status", "exec", "release", "forget":
		if len(positional) != 1 {
			return errors.New("workspace command requires exactly one workspace ID")
		}
		a.WorkspaceID = positional[0]
		if err := recordid.ValidateTaskID(a.WorkspaceID); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown workspace action %q", a.WorkspaceAction)
	}
	if a.WorkspaceOperationID != "" {
		if err := recordid.ValidateTaskID(a.WorkspaceOperationID); err != nil {
			return err
		}
	}
	if _, err := workspacedispatch.ParseBudget(a.WorkspaceBudget); err != nil {
		return err
	}
	duration, err := time.ParseDuration(watch)
	if err != nil || duration < 0 {
		return errors.New("workspace watch must be a finite nonnegative duration")
	}
	a.Watch = duration
	for _, argument := range a.ExecArguments {
		if strings.ContainsRune(argument, 0) {
			return errors.New("workspace command arguments cannot contain NUL")
		}
	}
	return a.ValidatePaths()
}

func validateWorkspaceListArguments(a commandinput.Values, positional []string) error {
	if err := command.NoPositional("workspace list", positional); err != nil {
		return err
	}
	if a.WorkspaceAfter != "" {
		if err := recordid.ValidateTaskID(a.WorkspaceAfter); err != nil {
			return err
		}
	}
	if a.WorkspaceLimit < 1 || a.WorkspaceLimit > commandinput.DefaultWorkspacePageSize {
		return errors.New("workspace list limit must be between 1 and 50")
	}
	return nil
}

func ExtractExecArguments(a *commandinput.Values, rest []string) ([]string, error) {
	if a.Command != "workspace" || a.WorkspaceAction != "exec" {
		return rest, nil
	}
	for i, arg := range rest {
		if arg == "--" {
			if i+1 == len(rest) || rest[i+1] == "" {
				return nil, errors.New("workspace exec requires a command after --")
			}
			a.ExecArguments = append([]string(nil), rest[i+1:]...)
			return rest[:i], nil
		}
	}
	// Help must remain usable without a command payload.
	for _, arg := range rest {
		if arg == "--help" || arg == "-h" {
			return rest, nil
		}
	}
	return nil, errors.New("workspace exec requires a command after --")
}

func ValidateTyped(a *commandinput.Values) error {
	var positional []string
	if a.WorkspaceAction != "list" {
		positional = []string{a.WorkspaceID}
	}
	return Validate(a, positional, a.Watch.String())
}
