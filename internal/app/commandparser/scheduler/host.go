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
	retentionAgeSet       bool
	retentionChangeSet    bool
}

func (a *Host) Note(name string) {
	switch name {
	case "scheduler-host-read-fd", "scheduler-host-write-fd":
		a.SchedulerResident = true
	case "retention-older-than":
		a.retentionAgeSet = true
	case "save-retention", "disable-retention":
		a.retentionChangeSet = true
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
		fs.StringVar(&v.SchedulerRetentionOlderThan, "retention-older-than", "", "retire task history older than AGE (e.g. 30d) every 24h for this serve, overriding any saved setting")
		fs.BoolVar(&v.SchedulerSaveRetention, "save-retention", false, "save --retention-older-than for future scheduler starts on this root")
		fs.BoolVar(&v.SchedulerDisableRetention, "disable-retention", false, "disable automatic retention and clear the saved age on this root")
	}
}

func (a *Host) Validate(v commandinput.Values, positional []string) error {
	if a.SchedulerResident && (v.SchedulerAction != "run" || a.SchedulerHostReadFD != 3 || a.SchedulerHostWriteFD != 4) {
		return errors.New("scheduler resident requires its exact inherited host channels")
	}
	ageSet := a.retentionAgeSet || v.SchedulerRetentionOlderThan != ""
	if err := a.validateRetentionFlags(v.SchedulerOptions, ageSet); err != nil {
		return err
	}
	if ageSet {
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

func (a Host) validateRetentionFlags(v commandinput.SchedulerOptions, ageSet bool) error {
	change := a.retentionChangeSet || v.SchedulerSaveRetention || v.SchedulerDisableRetention
	switch {
	case v.SchedulerAction != "serve" && (change || ageSet):
		return errors.New("automatic retention options require scheduler serve")
	case v.SchedulerHandoff != "" && change:
		return errors.New("omit --save-retention and --disable-retention during --scheduler-handoff")
	case v.SchedulerDisableRetention && (ageSet || v.SchedulerSaveRetention):
		return errors.New("--disable-retention cannot be combined with --retention-older-than or --save-retention")
	case v.SchedulerSaveRetention && !ageSet:
		return errors.New("--save-retention requires --retention-older-than AGE")
	}
	return nil
}
