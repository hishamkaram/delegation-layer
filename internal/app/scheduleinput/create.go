package scheduleinput

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulebrief"
	taskbriefinput "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/reviewtarget"

	"github.com/hishamkaram/delegation-layer/internal/config"
	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	scheduleinstant "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/instant"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

// Prepare validates only input and filesystem boundaries. The
// caller supplies clock and ID sources; neither providers nor storage are used.
func Prepare(a commandinput.Values, team *taskteam.TeamTarget, now func() time.Time, newID func() (string, error)) (schedulecommand.CreateInput, error) {
	if err := ValidateShape(a); err != nil {
		return schedulecommand.CreateInput{}, err
	}
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return schedulecommand.CreateInput{}, schedulecommand.InvalidInput(err)
	}
	if err := reviewtarget.Apply(&a); err != nil {
		return schedulecommand.CreateInput{}, schedulecommand.InvalidInput(err)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return schedulecommand.CreateInput{}, err
	}
	root, cwd, err := config.ValidateDirectories(root, a.Cwd)
	if err != nil {
		return schedulecommand.CreateInput{}, classifyScheduleDirectoryError(err)
	}
	request := schedulerequest.Request{Provider: a.Provider, Auto: a.Auto, CanonicalCwd: cwd, Config: a.Config, Team: team}
	if request.Config.ReviewTarget != nil {
		target := *request.Config.ReviewTarget
		request.Config.ReviewTarget = &target
	}
	if _, err = schedulerequest.MarshalRequest(request); err != nil {
		return schedulecommand.CreateInput{}, schedulecommand.InvalidInput(err)
	}
	var brief []byte
	if a.BriefBytes != nil {
		brief, err = taskbriefinput.ReadBriefInput(a.Brief, a.BriefBytes)
		err = schedulebrief.Classify(err)
	} else {
		brief, err = schedulebrief.Read(a.Brief, taskbriefinput.ReadBrief)
	}
	if err != nil {
		return schedulecommand.CreateInput{}, err
	}
	id, createdAt, err := captureScheduleIdentity(a.ScheduleID, now, newID)
	if err != nil {
		return schedulecommand.CreateInput{}, err
	}
	return schedulecommand.CreateInput{
		Root: root, ID: id, CreatedAt: createdAt, Cron: a.ScheduleCron,
		Timezone: a.ScheduleTimezone, TimezoneSet: a.ScheduleTimezoneSet, Request: request, Brief: brief, Hook: a.ScheduleHook,
	}, nil
}

func ValidateShape(a commandinput.Values) error {
	if a.Brief != "" && a.BriefBytes != nil {
		return schedulecommand.InvalidInput(errors.New("schedule brief requires exactly one file or text source"))
	}
	if (a.Brief == "" && a.BriefBytes == nil) || !filepath.IsAbs(a.Cwd) {
		return schedulecommand.InvalidInput(errors.New("schedule create requires --brief FILE and --cwd ABS"))
	}
	if a.ScheduleCron == "" {
		return schedulecommand.InvalidInput(errors.New("schedule create requires --cron RULE"))
	}
	if a.ScheduleTimezoneSet && a.ScheduleTimezone == "" {
		return schedulecommand.InvalidInput(errors.New("schedule --timezone must not be empty"))
	}
	return nil
}

func classifyScheduleDirectoryError(err error) error {
	if !errors.Is(err, fs.ErrPermission) && (errors.Is(err, config.ErrInvalidCwd) || errors.Is(err, config.ErrRootWorkspaceOverlap)) {
		return schedulecommand.InvalidInput(err)
	}
	return err
}

func captureScheduleIdentity(requested string, now func() time.Time, newID func() (string, error)) (string, time.Time, error) {
	id := requested
	if id == "" {
		var err error
		id, err = newID()
		if err != nil {
			return "", time.Time{}, fmt.Errorf("allocate schedule ID: %w", err)
		}
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return "", time.Time{}, schedulecommand.InvalidInput(err)
	}
	createdAt := now().UTC()
	if err := scheduleinstant.ValidateInstant("schedule created_at", createdAt); err != nil {
		return "", time.Time{}, err
	}
	return id, createdAt, nil
}
