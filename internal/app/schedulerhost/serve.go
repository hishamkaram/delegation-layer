package schedulerhost

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification"
	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

func executable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return verifiedexec.LocatePath(path)
}

type Startup struct {
	RunnerExecutable string
	Environment      []string
	Open             func(context.Context, string, bool) (*taskdir.Store, error)
	Retention        func(string) hostretention.Config
	Handoff          func(root, operation, executable string) (Snapshot, error)
}

func (startup Startup) Serve(ctx context.Context, a commandinput.Values) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	if err := processplacement.CheckIndependentHost(ctx, startup.Environment); err != nil {
		code := 1
		if errors.Is(err, processplacement.ErrHostContained) {
			code = 2
		}
		return commandfailure.Result(response, err, code)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if a.Runner != "" {
		return commandfailure.Result(response, errors.New("scheduler serve requires the colocated managed delegate-run; omit --runner"), 2)
	}
	if pending, checkErr := activation.Pending(root); checkErr != nil {
		return commandfailure.Result(response, checkErr, 1)
	} else if pending {
		response.Pending = &controlresponse.Pending{Kind: "scheduler"}
		response.Scheduler = &hostview.Response{State: "waiting_for_upgrade", NextAction: "inspect_upgrade_status"}
		return response, 3, nil
	}
	runner, err := installedrunner.ResolveRunner("", startup.RunnerExecutable)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	self, err := executable()
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	return startup.run(ctx, a, root, runner, self)
}

func (startup Startup) run(ctx context.Context, a commandinput.Values, root, runner, self string) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	restart := false
	upgrade := &host.Upgrade{
		PueueConfig: a.PueueConfig, Pending: activation.Pending, Restart: func() { restart = true },
		RecoverySessionLost: recoverySessionLost, Interrupted: interrupt.Requested,
	}
	if a.SchedulerHandoff != "" {
		upgrade.Handoff = func() (string, string, error) {
			return startup.verifyReplacement(a, root, self)
		}
		// Reject unapproved channels before touching scheduler storage. The
		// host repeats this check under H before publishing its epoch.
		if _, _, err := upgrade.Handoff(); err != nil {
			return commandfailure.Result(response, err, 1)
		}
	}
	store, err := startup.Open(ctx, root, true)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
		if restart && resultErr == nil && exitCode == 0 {
			snapshot := Snapshot{Active: true, RetentionOlderThan: a.SchedulerRetentionOlderThan, PueueConfig: a.PueueConfig}
			restartErr := restartHost(ctx, root, self, snapshot, startup.Environment)
			result, exitCode, resultErr = commandfailure.Result(response, restartErr, 1)
		}
	}()
	response.RootID = store.RootID
	schedules, err := scheduler.OpenOrInitialize(ctx, store)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if err = schedules.Close(); err != nil {
		return commandfailure.Result(response, err, 1)
	}
	args := []string{"--root", root, "scheduler", "run"}
	if a.PueueConfig != "" {
		args = append(args, "--pueue-config", a.PueueConfig)
	}
	defer notification.Start(ctx, root)()
	err = host.Serve(ctx, host.Config{
		Store: store, Executable: self, RunnerExecutable: runner, Args: args,
		Environment: startup.Environment, Directory: root,
		Retention: startup.Retention(root),
		Upgrade:   upgrade,
	})
	if err == nil {
		response.Scheduler = &hostview.Response{State: "stopped"}
	}
	return commandfailure.Result(response, err, ResultCode(err))
}

func (startup Startup) verifyReplacement(a commandinput.Values, root, self string) (string, string, error) {
	if startup.Handoff == nil {
		return "", "", activation.ErrConflict
	}
	s, err := startup.Handoff(root, a.SchedulerHandoff, self)
	if err != nil {
		return "", "", err
	}
	if !s.Active || s.Epoch == "" || s.PueueConfig != a.PueueConfig || s.RetentionOlderThan != a.SchedulerRetentionOlderThan {
		return "", "", activation.ErrConflict
	}
	return a.SchedulerHandoff, s.Epoch, nil
}
