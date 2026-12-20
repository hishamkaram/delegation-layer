package schedulerhost

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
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
	runner, err := installedrunner.ResolveRunner("", startup.RunnerExecutable)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	self, err := executable()
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	store, err := startup.Open(ctx, root, true)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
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
	err = host.Serve(ctx, host.Config{
		Store: store, Executable: self, RunnerExecutable: runner, Args: args,
		Environment: startup.Environment, Directory: root,
		Retention: startup.Retention(root),
	})
	if err == nil {
		response.Scheduler = &hostview.Response{State: "stopped"}
	}
	return commandfailure.Result(response, err, ResultCode(err))
}
