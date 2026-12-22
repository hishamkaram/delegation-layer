package scheduler

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/retention"
)

type Host struct {
	SchedulerRetentionAge time.Duration
	SchedulerHostReadFD   int
	SchedulerHostWriteFD  int
	SchedulerResident     bool
}

func (a *Host) Note(name string) {
	if name == "scheduler-host-read-fd" || name == "scheduler-host-write-fd" {
		a.SchedulerResident = true
	}
}

func (a *Host) Register(fs *flag.FlagSet, v *commandinput.Values) {
	switch v.SchedulerAction {
	case "run":
		fs.IntVar(&a.SchedulerHostReadFD, "scheduler-host-read-fd", 0, "private host channel")
		fs.IntVar(&a.SchedulerHostWriteFD, "scheduler-host-write-fd", 0, "private resident channel")
	case "serve":
		fs.Func("scheduler-handoff", "private installation handoff", func(operation string) error {
			if operation == "" || v.SchedulerHandoff != "" {
				return errors.New("expected one scheduler handoff operation")
			}
			v.SchedulerHandoff = operation
			return nil
		})
		fs.StringVar(&v.SchedulerRetentionOlderThan, "retention-older-than", "", "opt in: retire task history older than AGE (e.g. 30d) every 24h while serving")
	}
}

func (a *Host) Validate(v commandinput.Values, positional []string) error {
	if a.SchedulerResident && (v.SchedulerAction != "run" || a.SchedulerHostReadFD != 3 || a.SchedulerHostWriteFD != 4) {
		return errors.New("scheduler resident requires its exact inherited host channels")
	}
	if v.SchedulerRetentionOlderThan != "" {
		age, err := retention.ParseAge(v.SchedulerRetentionOlderThan)
		if err != nil {
			return fmt.Errorf("--retention-older-than: %w", err)
		}
		a.SchedulerRetentionAge = age
	}
	switch v.SchedulerAction {
	case "serve", "status", "stop", "run", "migrate":
		return command.NoPositional("scheduler "+v.SchedulerAction, positional)
	default:
		return errors.New("scheduler requires serve, status, stop, run or migrate")
	}
}
