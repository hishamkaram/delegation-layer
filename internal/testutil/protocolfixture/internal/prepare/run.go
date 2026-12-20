package prepare

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskinput"
	injection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	fixtureoutput "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/output"
)

// fixtureBudget is this fixture's own explicit request budget when -budget is
// omitted. Production admission has no implicit budget; the fixture always
// writes an explicit one.
const fixtureBudget = "30m"

const fixtureConfig = "{\"kind\":\"finite-protocolfixture\",\"containment\":\"fixture-local\",\"approval\":\"never\"}\n"

// This is a fixture protocol diagnostic, never executable byte provenance.
const fixtureRuntimeVersion = "protocolfixture-v1"

type prepareOptions struct {
	root, taskID, cwd, briefFile, provider, mode string
	priorTaskID, priorConversation               string
	budget                                       policy.ExecutionBudget
	checkpoints                                  *injection.Injector
}

func parsePrepareArgs(args []string) (*prepareOptions, int) {
	fs := flag.NewFlagSet("prepare", flag.ContinueOnError)
	o := &prepareOptions{}
	fs.StringVar(&o.root, "root", "", "store root")
	fs.StringVar(&o.taskID, "task-id", "", "task ID")
	fs.StringVar(&o.cwd, "canonical-cwd", "", "workspace")
	fs.StringVar(&o.briefFile, "brief-file", "", "finite UTF-8 brief")
	fs.StringVar(&o.provider, "provider", config.ProviderFixture, "explicit fake provider")
	fs.StringVar(&o.mode, "mode", config.ModeReadOnly, "requested permission")
	fs.StringVar(&o.priorTaskID, "prior-task-id", "", "exact predecessor task ID")
	fs.StringVar(&o.priorConversation, "prior-conversation", "", "exact prior fake conversation")
	budget := fs.String("budget", fixtureBudget, "explicit task budget: a positive duration or unlimited")
	o.checkpoints = injection.Register(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return nil, 2
	}
	if o.root == "" || o.taskID == "" || o.cwd == "" || o.briefFile == "" {
		return nil, 2
	}
	if (o.priorTaskID == "") != (o.priorConversation == "") {
		return nil, 2
	}
	var err error
	o.budget, err = policy.ParseExecutionBudget(*budget)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return nil, 2
	}
	o.root, o.cwd, err = config.ValidateDirectories(o.root, o.cwd)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return nil, 2
	}
	if _, err = config.ValidateBriefFile(o.briefFile); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return nil, 2
	}
	return o, 0
}

func readBriefFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := boundedio.ReadBounded(f, config.MaxBriefBytes)
	return data, errors.Join(readErr, f.Close())
}

func fixtureSupervisor(root, rootID string) supervisorref.SupervisorRef {
	return supervisorref.SupervisorRef{Endpoint: "fixture://" + rootID, ConfigPath: filepath.Join(root, "fixture-supervisor.json"), ConfigDigest: taskdigest.ComputeSHA256([]byte(fixtureConfig)), ObservedVersion: "fixture-v1"}
}

func ensureFixtureConfig(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		data, readErr := readBriefFile(path)
		if readErr != nil {
			return readErr
		}
		if string(data) != fixtureConfig {
			return errors.New("fixture supervisor configuration changed")
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(f, fixtureConfig)
	return errors.Join(writeErr, f.Close())
}

func fixtureMetadata(s *taskdir.Store, req *taskspec.TaskRecord) (*taskmeta.MetaRecord, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	spec, err := controlrecord.MarshalCanonical(req)
	if err != nil {
		return nil, err
	}
	sup := fixtureSupervisor(s.Root, s.RootID)
	if err = ensureFixtureConfig(sup.ConfigPath); err != nil {
		return nil, err
	}
	return &taskmeta.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: req.TaskID, SpecSHA256: taskdigest.ComputeSHA256(spec),
		RequestedConfig: req.RequestedConfig, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-local", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte(fixtureConfig))},
		Containment: "fixture-local", Approval: "never", ProviderExecutable: executable, ProviderVersion: fixtureRuntimeVersion, PublisherBuild: fixtureRuntimeVersion, PublisherVersion: "1",
		Predicate: predicateref.FixturePredicateRef(), SupervisorConfig: sup, CreatedAt: "2026-09-13T00:00:00Z",
	}, nil
}

func Run(args []string, cleanupResult *cleanup.Result) int {
	opts, code := parsePrepareArgs(args)
	if code != 0 {
		return code
	}
	brief, err := readBriefFile(opts.briefFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s, err := taskdir.InitStore(opts.root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cleanupResult.CloseStore(s)
	req := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: opts.taskID, Provider: opts.provider, Mode: opts.mode, CanonicalCwd: opts.cwd, RequestedConfig: taskrequest.TaskConfig{Budget: opts.budget.String()}, BudgetNanos: opts.budget.Nanos(), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	if opts.priorTaskID != "" {
		req.PriorSession = &taskspec.PriorSession{Provider: opts.provider, ConversationID: opts.priorConversation, PredecessorTaskID: opts.priorTaskID}
	}
	if err = taskinput.NormalizeTaskRecord(s.Root, req); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	meta, err := fixtureMetadata(s, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s.SetFaultInjector(opts.checkpoints)
	td, err := s.CreateTask(opts.taskID, req, brief, meta)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cleanupResult.CloseTask(td)
	if err = opts.checkpoints.Prepared(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return fixtureoutput.JSON(map[string]any{"status": "prepared", "task_id": opts.taskID, "root_id": s.RootID, "brief_sha": req.BriefSHA256, "spec_sha": meta.SpecSHA256})
}
