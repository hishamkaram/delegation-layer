package schedule

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/content"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/teamtarget"
	"github.com/hishamkaram/delegation-layer/internal/config"
	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
)

const DefaultPageSize = 50

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.Root, "root", "", "absolute state root")
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	switch a.ScheduleAction {
	case "create":
		a.ScheduleHook = &schedulehookcontract.FailureHook{Threshold: 1, Timeout: 10 * time.Second}
		fs.StringVar(&a.ScheduleHook.Executable, "failure-hook", "", "absolute failure-hook executable")
		fs.Int64Var(&a.ScheduleHook.Threshold, "failure-threshold", 1, "consecutive failures before notification")
		fs.DurationVar(&a.ScheduleHook.Timeout, "failure-hook-timeout", 10*time.Second, "bounded hook timeout")
		teamtarget.Register(fs, a)
		fs.StringVar(&a.ScheduleID, "id", "", "schedule ID")
		fs.StringVar(&a.Brief, "brief", "", "brief file")
		fs.StringVar(&a.Cwd, "cwd", "", "working directory")
		fs.StringVar(&a.Provider, "provider", "", "requested provider")
		fs.BoolVar(&a.Auto, "auto", false, "request automatic provider selection")
		fs.StringVar(&a.ScheduleCron, "cron", "", "five-field cron rule")
		fs.StringVar(&a.ScheduleTimezone, "timezone", "", "named timezone")
		fs.StringVar(&a.Config.Model, "model", "", "requested model")
		fs.StringVar(&a.Config.Effort, "effort", "", "requested effort")
		fs.StringVar(&a.Config.Permission, "permission", "", "requested permission")
		fs.StringVar(&a.Config.Budget, "budget", "", "required positive duration or unlimited")
		fs.StringVar(&a.Config.OutputSilenceTimeout, "output-silence-timeout", "", "opt-in provider output silence timeout; 0 disables")
		fs.StringVar(&a.Config.NativeTimeout, "native-timeout", "", "requested native timeout")
		fs.StringVar(&a.ReviewTarget, "review-target", "", "requested review target")
	case "policy":
		if a.SchedulePolicyOperation == "set" {
			fs.StringVar(&a.ScheduleQuotaHold, "quota-hold", "", "on or off")
			fs.StringVar(&a.ScheduleQuotaMaxHold, "quota-max-hold", "", "maximum quota hold duration")
		}
	case "list":
		fs.StringVar(&a.ScheduleAfter, "after", "", "schedule cursor")
		fs.IntVar(&a.ScheduleLimit, "limit", DefaultPageSize, "schedules per page")
	case "history":
		fs.StringVar(&a.ScheduleBefore, "before", "", "exclusive RFC3339Nano history cursor")
		fs.IntVar(&a.ScheduleLimit, "limit", DefaultPageSize, "history entries per page")
	}
}

func ValidatePositionals(a *commandinput.Values, positional []string) error {
	switch a.ScheduleAction {
	case "create", "list":
		return command.NoPositional("schedule "+a.ScheduleAction, positional)
	case "show", "health", "policy", "history", "pause", "resume", "delete":
		if len(positional) != 1 {
			return fmt.Errorf("schedule %s requires exactly one schedule ID", a.ScheduleAction)
		}
		a.ScheduleID = positional[0]
		return nil
	case "execution":
		if len(positional) != 1 {
			return errors.New("schedule execution requires exactly one task ID")
		}
		a.TaskID = positional[0]
		return nil
	default:
		return fmt.Errorf("unknown schedule action %q", a.ScheduleAction)
	}
}

func ValidateCreate(a *commandinput.Values) error {
	if a.ScheduleAction != "create" {
		return nil
	}
	if err := content.ValidateSources(a.Brief, a.BriefBytes, false); err != nil {
		return err
	}
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return err
	}
	if a.ScheduleHook == nil {
		return teamtarget.Validate(*a)
	}
	if a.ScheduleHook.Executable == "" {
		if a.ScheduleHook.Threshold != 1 || a.ScheduleHook.Timeout != 10*time.Second {
			return errors.New("failure threshold/timeout require --failure-hook")
		}
		a.ScheduleHook = nil
	} else if err := schedulehookcontract.ValidateFailureHook(a.ScheduleHook); err != nil {
		return err
	}
	return teamtarget.Validate(*a)
}

func Validate(a *commandinput.Values, fs *flag.FlagSet) error {
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "timezone" {
			a.ScheduleTimezoneSet = true
		}
	})
	if err := a.ValidatePaths(); err != nil {
		return err
	}
	if err := ValidatePositionals(a, fs.Args()); err != nil {
		return err
	}
	return ValidateCreate(a)
}
