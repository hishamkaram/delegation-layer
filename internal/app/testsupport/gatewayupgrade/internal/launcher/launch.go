package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	guilocator "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/locator"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/launchproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/nativeprofile"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayupgrade/internal/launchjob"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// Only launchd is doubled. Manager owns the actual private request, claim,
// Finish, natural-exit observation and cleanup; the child enters public RunContext.
type Fixture struct {
	manager      *gatewayservice.Manager
	dependencies app.Dependencies
	profile      *nativeprofile.Profile
	mu           sync.Mutex
	jobs         map[string]*gatewayGUIInvocation
	invocations  []*gatewayGUIInvocation
	children     sync.WaitGroup
	fault        error
	childControl gatewayservice.GUIUpgradeControl
}

type gatewayGUIInvocation struct {
	request guiupgrade.Request
	target  string
	running bool
	exit    int
	claimed bool
	result  bool
	joined  bool
	cleaned bool
	noStart bool
}

func New(t *testing.T, parent context.Context, base string, dependencies app.Dependencies, profile *nativeprofile.Profile) *Fixture {
	t.Helper()
	executable, err := verifiedexec.LocatePath("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	f := &Fixture{dependencies: dependencies, profile: profile, jobs: make(map[string]*gatewayGUIInvocation)}
	f.manager, err = gatewayservice.New(gatewayservice.Config{
		Platform: servicedef.MacOS, ProfileDirectory: profile.Directory(), Executable: profile.Source().DelegateExecutable,
		Directory: filepath.Join(base, "gui-units"), ManagerExecutable: executable, UID: os.Getuid(),
		Path: envsnapshot.Value(dependencies.Gateway.Environment, "PATH"), Runner: f,
		RuntimeInactive: func(ctx context.Context) (bool, error) { return profile.RuntimeInactive(ctx, profile.Directory()) },
	})
	if err != nil {
		t.Fatal(err)
	}
	// Registered after Native cleanup hooks, so every GUI child joins first.
	t.Cleanup(func() { f.close(t, parent) })
	return f
}

func (f *Fixture) Probe(ctx context.Context, _ string, args []string) (int, error) {
	if len(args) != 2 || args[0] != "print" {
		return -1, errors.New("unexpected GUI probe")
	}
	if args[1] == fmt.Sprintf("gui/%d", os.Getuid()) {
		return 0, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, found := f.jobs[args[1]]; found {
		return 0, ctx.Err()
	}
	return 113, ctx.Err()
}

func (f *Fixture) Run(ctx context.Context, _ string, args []string) (gatewayservice.Result, error) {
	if len(args) == 3 && args[0] == "bootstrap" {
		return gatewayservice.Result{}, f.bootstrap(ctx, args[1], args[2])
	}
	if len(args) != 2 {
		return gatewayservice.Result{}, errors.New("unexpected GUI command")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	job, found := f.jobs[args[1]]
	if !found {
		return gatewayservice.Result{ExitCode: 113}, ctx.Err()
	}
	switch args[0] {
	case "print":
		if job.running {
			return gatewayservice.Result{Stdout: fmt.Appendf(nil, "state = running\npid = %d\n", os.Getpid())}, ctx.Err()
		}
		return gatewayservice.Result{Stdout: fmt.Appendf(nil, "state = not running\nlast exit code = %d\n", job.exit)}, ctx.Err()
	case "bootout":
		var err error
		job.joined, err = launchproof.Marker(job.request, "joined")
		if err != nil {
			return gatewayservice.Result{}, err
		}
		delete(f.jobs, args[1])
		return gatewayservice.Result{}, ctx.Err()
	default:
		return gatewayservice.Result{}, errors.New("unsupported GUI command")
	}
}

func (f *Fixture) bootstrap(ctx context.Context, domain, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	job, err := launchjob.Decode(data)
	if err != nil {
		return err
	}
	if len(job.Arguments) < 2 {
		return errors.New("GUI plist has no fixed entry")
	}
	arguments, err := app.ParseArguments(job.Arguments[1:])
	if err != nil || arguments.Gateway.Action != "upgrade" || arguments.Gateway.Preview || !arguments.Gateway.AcceptExecutionPolicyRemoval {
		return prooferr.Classify(task.ErrRequestConflict, err)
	}
	request, err := guilocator.Read(arguments.Gateway.GUIUpgradeRequest, f.profile.Directory())
	if err != nil || request.RuntimePATH != job.Path || request.Executable != job.Arguments[0] || request.Root != arguments.Root {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	invocation := &gatewayGUIInvocation{request: request, target: domain + "/" + job.Label, running: true}
	f.mu.Lock()
	for _, previous := range f.invocations {
		if previous.request.Invocation == request.Invocation {
			f.mu.Unlock()
			return errors.New("same GUI invocation bootstrapped twice")
		}
	}
	f.jobs[invocation.target] = invocation
	f.invocations = append(f.invocations, invocation)
	f.children.Add(1)
	f.mu.Unlock()
	child, cancel := context.WithDeadline(context.WithoutCancel(ctx), request.Deadline)
	go func() { defer f.children.Done(); defer cancel(); f.runChild(child, invocation, job) }()
	return nil
}

func (f *Fixture) runChild(ctx context.Context, invocation *gatewayGUIInvocation, job launchjob.Job) {
	dependencies := f.dependencies
	input := *dependencies.Gateway
	input.Executable, input.Environment, input.GUIUpgrade = job.Arguments[0], []string{"PATH=" + job.Path}, f.manager
	if f.childControl != nil {
		input.GUIUpgrade = f.childControl
	}
	// App must capture the child itself and construct real NativeMaintenance.
	input.NativeMaintenance = nil
	dependencies.Gateway, dependencies.Environment = &input, input.Environment
	var output, diagnostic bytes.Buffer
	code := app.RunContext(ctx, job.Arguments[1:], &output, &diagnostic, dependencies)
	claimed, claimErr := launchproof.Marker(invocation.request, "claim")
	result, resultErr := launchproof.ReadResult(invocation.request, code)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fault = errors.Join(f.fault, claimErr, resultErr)
	invocation.claimed, invocation.result = claimed, result
	invocation.exit, invocation.running = code, false
}

func (f *Fixture) Control() gatewayservice.GUIUpgradeControl { return f.manager }

func (f *Fixture) AssertCompleted(t *testing.T, ctx context.Context, arguments []string, dependencies app.Dependencies, response gatewayreply.Response, operation string) {
	t.Helper()
	f.children.Wait()
	f.mu.Lock()
	invocations := make([]gatewayGUIInvocation, len(f.invocations))
	for index, invocation := range f.invocations {
		invocations[index] = *invocation
	}
	jobs, fault := len(f.jobs), f.fault
	f.mu.Unlock()
	if len(invocations) == 0 || jobs != 0 || fault != nil {
		t.Fatalf("GUI route bypassed custody or left a job: invocations=%d jobs=%d fault=%v", len(invocations), jobs, fault)
	}
	assertGatewayGUICustody(t, invocations, operation)
	// Completed replay is a public command, not another GUI child bootstrap.
	before := len(invocations)
	var output, diagnostic bytes.Buffer
	code := app.RunContext(ctx, arguments, &output, &diagnostic, dependencies)
	f.mu.Lock()
	after := len(f.invocations)
	f.mu.Unlock()
	var replay gatewayreply.Response
	if err := json.Unmarshal(output.Bytes(), &replay); err != nil || code != 0 || replay.Upgrade == nil || replay.Upgrade.Supervisor != response.Upgrade.Supervisor || after != before {
		t.Fatalf("completed public GUI replay changed outcome or bootstrapped: code=%d err=%v", code, err)
	}
}

func assertGatewayGUICustody(t *testing.T, invocations []gatewayGUIInvocation, operation string) {
	t.Helper()
	for index, invocation := range invocations {
		if !invocation.claimed || !invocation.result || !invocation.joined || !invocation.cleaned || invocation.noStart || invocation.running {
			t.Fatal("GUI invocation skipped real claim, Finish or natural-exit join")
		}
		if index > 0 && (invocation.request.ExpectedOperation != operation || invocation.request.PATHSource != "prior_receipt") {
			t.Fatal("explicit GUI reconciliation lost exactA or retained PATH")
		}
	}
}

func (f *Fixture) ObserveFinishedInvocation() {
	f.mu.Lock()
	if len(f.invocations) == 0 {
		f.mu.Unlock()
		return
	}
	last := f.invocations[len(f.invocations)-1]
	f.mu.Unlock()
	cleaned, cleanErr := launchproof.Marker(last.request, "cleaned")
	noStart, proofErr := launchproof.Marker(last.request, "not_started")
	f.mu.Lock()
	defer f.mu.Unlock()
	last.cleaned, last.noStart = cleaned, noStart
	f.fault = errors.Join(f.fault, cleanErr, proofErr)
}

func (f *Fixture) close(t *testing.T, parent context.Context) {
	t.Helper()
	f.children.Wait()
	f.mu.Lock()
	var pending *gatewayGUIInvocation
	for _, job := range f.jobs {
		pending = job
	}
	f.mu.Unlock()
	if pending != nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), hanglimit.Duration)
		defer cancel()
		_, err := f.manager.RunGUIUpgrade(ctx, pending.request)
		var noStart *guiupgrade.NotStartedError
		if err != nil && !errors.As(err, &noStart) {
			t.Errorf("GUI fixture retained unresolved transport: %v", err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.jobs) != 0 || f.fault != nil {
		t.Errorf("GUI fixture did not join/clean: jobs=%d fault=%v", len(f.jobs), f.fault)
	}
}
