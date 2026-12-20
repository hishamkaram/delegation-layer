package claim

import (
	"flag"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	injection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/claimfailure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/eventlog"
	fixtureoutput "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/output"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/runnerstart"
)

type claimOptions struct {
	runnerstart.Options
	root, kind                            string
	endpoint, configPath, digest, version string
	consume                               bool
}

func runAdmissionClaim(cleanupResult *cleanup.Result, td *taskdir.TaskDir, o *claimOptions) int {
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
	}
	sup := meta.SupervisorConfig
	if o.endpoint != "" {
		sup.Endpoint = o.endpoint
	}
	if o.configPath != "" {
		sup.ConfigPath = o.configPath
	}
	if o.digest != "" {
		sup.ConfigDigest = o.digest
	}
	if o.version != "" {
		sup.ObservedVersion = o.version
	}
	permit, err := td.PrepareSubmission(sup)
	if err != nil {
		return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
	}
	defer func() { cleanupResult.Report(permit.Release()) }()
	if err = o.Checkpoint.Event("submit-permit-issued", o.ID); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
	}
	if err = o.Checkpoint.Point("before-submit-consume"); err != nil {
		return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
	}
	if o.consume {
		if err = permit.Consume(); err != nil {
			return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
		}
		if err = o.Checkpoint.Point("after-submit-consume"); err != nil {
			return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
		}
		if err = eventlog.Record(o.Sink, "admission_sink", o.ID); err != nil {
			return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
		}
		if err = o.Checkpoint.Point("after-submit-sink"); err != nil {
			return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
		}
	}
	return fixtureoutput.JSON(map[string]any{"status": "submitted", "task_id": o.ID, "consumed": permit.IsConsumed()})
}

func runRunnerClaim(cleanupResult *cleanup.Result, td *taskdir.TaskDir, o *claimOptions) int {
	permit, code := runnerstart.Prepare(cleanupResult, td, &o.Options)
	if code != 0 {
		return code
	}
	defer func() { cleanupResult.Report(permit.Release()) }()
	if o.consume {
		if code = runnerstart.Consume(td, permit, &o.Options); code != 0 {
			return code
		}
	}
	return fixtureoutput.JSON(map[string]any{"status": "started", "task_id": o.ID, "consumed": permit.IsConsumed()})
}

func parseClaim(args []string) (*claimOptions, int) {
	fs := flag.NewFlagSet("claim", flag.ContinueOnError)
	o := &claimOptions{}
	fs.StringVar(&o.root, "root", "", "store root")
	fs.StringVar(&o.ID, "task-id", "", "task ID")
	fs.StringVar(&o.kind, "kind", "admission", "admission or runner")
	fs.StringVar(&o.Budget, "budget", "", "optional exact immutable budget")
	fs.StringVar(&o.Sink, "fake-sink-event", "", "actual fake side-effect entry trace")
	fs.StringVar(&o.endpoint, "sup-endpoint", "", "supervisor endpoint override")
	fs.StringVar(&o.configPath, "sup-config", "", "supervisor config override")
	fs.StringVar(&o.digest, "sup-digest", "", "supervisor digest override")
	fs.StringVar(&o.version, "sup-version", "", "supervisor version override")
	fs.IntVar(&o.PID, "pid", 0, "finite fake provider PID")
	fs.BoolVar(&o.consume, "consume-permit", true, "consume issued authority")
	o.Checkpoint = injection.Register(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || o.root == "" || o.ID == "" {
		return nil, 2
	}
	if o.kind != "admission" && o.kind != "runner" {
		return nil, 2
	}
	return o, 0
}

func Run(args []string, cleanupResult *cleanup.Result) int {
	o, code := parseClaim(args)
	if code != 0 {
		return code
	}
	s, err := taskdir.OpenStore(o.root)
	if err != nil {
		if o.kind == "runner" {
			return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
		}
		return claimfailure.Exit(err, task.ErrAlreadySubmitted, 10)
	}
	defer cleanupResult.CloseStore(s)
	s.SetFaultInjector(o.Checkpoint)
	td, err := s.OpenTask(o.ID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cleanupResult.CloseTask(td)
	if o.kind == "admission" {
		return runAdmissionClaim(cleanupResult, td, o)
	}
	return runRunnerClaim(cleanupResult, td, o)
}
