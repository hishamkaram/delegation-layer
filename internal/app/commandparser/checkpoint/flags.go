package checkpoint

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
)

// DefaultPageSize is both the default and the largest list page.
const DefaultPageSize = 50

func Register(fs *flag.FlagSet, a *commandinput.Values, watch *string) {
	fs.StringVar(&a.Root, "root", "", "absolute state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	switch a.CheckpointAction {
	case "create":
		fs.StringVar(&a.Cwd, "cwd", "", "absolute ordinary Git checkout")
		fs.StringVar(&a.WorkspaceID, "workspace", "", "managed workspace ID")
		fs.StringVar(&a.CheckpointBudget, "budget", "", "finite helper budget (default: 5m)")
	case "status":
		fs.StringVar(&a.CheckpointOperationID, "operation", "", "acknowledged removal operation ID")
		fs.StringVar(watch, "watch", "0s", "finite checkpoint observation bound")
	case "list":
		fs.StringVar(&a.CheckpointAfter, "after", "", "checkpoint cursor from a previous page")
		fs.IntVar(&a.CheckpointLimit, "limit", DefaultPageSize, "checkpoints per page")
	case "remove":
		fs.StringVar(&a.CheckpointBudget, "budget", "", "finite helper budget (default: 5m)")
	}
}

func Validate(a *commandinput.Values, positional []string, watch string) error {
	var err error
	switch a.CheckpointAction {
	case "create":
		err = validateCheckpointCreation(*a, positional)
	case "status", "remove":
		err = validateCheckpointID(a, positional)
	case "list":
		err = validateCheckpointList(*a, positional)
	default:
		return fmt.Errorf("unknown checkpoint action %q", a.CheckpointAction)
	}
	if err != nil {
		return err
	}
	if a.CheckpointOperationID != "" {
		if err = recordid.ValidateTaskID(a.CheckpointOperationID); err != nil {
			return err
		}
	}
	if _, err = workspacedispatch.ParseBudget(a.CheckpointBudget); err != nil {
		return err
	}
	duration, err := time.ParseDuration(watch)
	if err != nil || duration < 0 {
		return errors.New("checkpoint watch must be a finite nonnegative duration")
	}
	a.Watch = duration
	return a.ValidatePaths()
}

// validateCheckpointCreation requires exactly one explicit target. No target
// is inferred from the current directory or from an omitted flag.
func validateCheckpointCreation(a commandinput.Values, positional []string) error {
	if err := command.NoPositional("checkpoint create", positional); err != nil {
		return err
	}
	if (a.Cwd == "") == (a.WorkspaceID == "") {
		return errors.New("checkpoint create requires exactly one of --cwd ABS or --workspace ID")
	}
	if a.WorkspaceID != "" {
		return recordid.ValidateTaskID(a.WorkspaceID)
	}
	if !filepath.IsAbs(a.Cwd) {
		return errors.New("checkpoint create --cwd must be absolute")
	}
	return nil
}

func validateCheckpointID(a *commandinput.Values, positional []string) error {
	if len(positional) != 1 {
		return fmt.Errorf("checkpoint %s requires exactly one checkpoint ID", a.CheckpointAction)
	}
	a.CheckpointID = positional[0]
	return recordid.ValidateTaskID(a.CheckpointID)
}

func validateCheckpointList(a commandinput.Values, positional []string) error {
	if err := command.NoPositional("checkpoint list", positional); err != nil {
		return err
	}
	if a.CheckpointAfter != "" {
		if err := recordid.ValidateTaskID(a.CheckpointAfter); err != nil {
			return err
		}
	}
	if a.CheckpointLimit < 1 || a.CheckpointLimit > DefaultPageSize {
		return errors.New("checkpoint list limit must be between 1 and 50")
	}
	return nil
}

func ValidateTyped(a *commandinput.Values) error {
	var positional []string
	if a.CheckpointAction == "status" || a.CheckpointAction == "remove" {
		positional = []string{a.CheckpointID}
	}
	return Validate(a, positional, a.Watch.String())
}
