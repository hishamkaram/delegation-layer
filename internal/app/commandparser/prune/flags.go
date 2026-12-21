package prune

import (
	"errors"
	"flag"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/retention"
)

func Spec[P any]() command.Spec[P] {
	return command.Spec[P]{Name: "tasks", AllowActionAfterSeparator: true, Summary: "Maintain local task history", Children: []command.Spec[P]{{
		Name:    "prune",
		Summary: "Preview or retire provably closed task history",
		ExitNotes: "  1 a task's evidence could not be assessed or a retirement conflicts; inspect faults. Nothing else was changed for that task.\n" +
			"  3 interrupted before every task was examined; rerun the same command to resume.\n",
		Operands: "",
		Notes: "\nRequired: --older-than AGE, a positive whole number of days, hours or minutes (30d, 12h, 90m). " +
			"Without --apply the command only reports what would be retired and changes nothing. " +
			"--apply retires each eligible task in bounded batches: its ID is fenced forever and its directory is removed. " +
			"The first --apply permanently marks the state root; older Delegate versions then refuse it. " +
			"Only closed, published or never-started local tasks are eligible; every unproven fact refuses the task with a reason. " +
			"Byte totals are logical file sizes, not freed space.\n",
		Example: []string{"delegate", "tasks", "prune", "--older-than", "30d", "--json"},
	}}}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	if a.TasksAction != "prune" {
		return
	}
	fs.StringVar(&a.PruneOlderThan, "older-than", "", "required minimum age since closure: positive whole days, hours or minutes (30d, 12h, 90m)")
	fs.BoolVar(&a.PruneApply, "apply", false, "retire eligible tasks; without it the command only previews")
}

func Validate(a commandinput.Values, positional []string, parsedAge *time.Duration) error {
	if a.TasksAction != "prune" {
		return errors.New("tasks requires prune")
	}
	if err := command.NoPositional("tasks prune", positional); err != nil {
		return err
	}
	if a.PueueConfig != "" || a.Runner != "" {
		return errors.New("tasks prune does not accept --pueue-config or --runner")
	}
	if a.PruneOlderThan == "" {
		return errors.New("tasks prune requires --older-than AGE")
	}
	age, err := retention.ParseAge(a.PruneOlderThan)
	if err != nil {
		return err
	}
	*parsedAge = age
	return nil
}
