package execution

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/capture"
	"github.com/hishamkaram/delegation-layer/internal/execution/launchcheck"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/processresult"
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type invocation struct {
	interaction *interactiveInvocation
	td          *taskdir.TaskDir
	cmd         *exec.Cmd
	// Only the native Start callback writes this disposition. Custody and
	// control errors returned afterward cannot revoke its Wait ownership.
	commandStarted      bool
	stdin               *os.File
	stdout              *capture.Stream
	stderr              *capture.Stream
	activity            func()
	launchFilesPrepared bool
	launchDeclaration   []string
	launchArguments     []string
	inherited           []string
	budget              *budgetOwner
	started             time.Time
	wait                chan error
}

// Run consumes one real permit, owns all capture/Wait/deadline workers, and
// finalizes under the same runner lease. The caller retains task/store handles
// until Run returns. Setup errors preserve the start guard without a new Start.
func Run(td *taskdir.TaskDir, permit *taskdir.StartPermit, plan Plan, opts Options) (result outcome.Result) {
	inherited := opts.inheritedEnvironment()
	if permit != nil {
		defer func() { result.Error = errors.Join(result.Error, permit.Release()) }()
	}
	allowRuntimeRefresh := opts.PreflightPlan != nil
	if err := validatePlan(td, permit, plan, allowRuntimeRefresh); err != nil {
		result.Error = err
		return result
	}
	if err := permit.Consume(); err != nil {
		result.Error = err
		return result
	}
	opts.emit("start-permit-consumed")
	i, err := prepareInvocation(td)
	if err != nil {
		result.Error = err
		return result
	}
	i.inherited = inherited
	request, _, err := td.PreparedRecords()
	if err != nil {
		result.Error = errors.Join(err, i.discard())
		return result
	}
	if request.ConnectorContext != nil {
		if _, supported := opts.Lifetime.(ProjectLifetime); !supported {
			result.Error = errors.Join(task.ErrInvalidPermit, errors.New("connector execution requires a project-aware lifetime"), i.discard())
			return result
		}
		opts.project = permit
	}
	protocol, user, err := transport.Select(request.RequestedConfig.Interactive, opts.Protocol, opts.Interaction, opts.Identity)
	if err != nil {
		result.Error = errors.Join(err, i.discard())
		return result
	}
	if protocol != nil {
		opts.Identity, err = i.prepareInteraction(protocol, user)
		if err != nil {
			result.Error = errors.Join(err, i.discard())
			return result
		}
		i.interaction.validateProject = opts.validateProject
	}
	return runPreparedInvocation(i, request, plan, opts, allowRuntimeRefresh)
}

func runPreparedInvocation(i *invocation, request *taskspec.TaskRecord, plan Plan, opts Options, allowRuntimeRefresh bool) (result outcome.Result) {
	launchPlan, startErr := prepareLaunchPlan(i, request, plan, opts, allowRuntimeRefresh)
	var outputEnded func(error)
	if i.interaction != nil {
		outputEnded = i.interaction.endOutput
	}
	go i.stdout.Run(opts.Identity, i.activity, outputEnded, opts.Hooks.Capture, opts.emit)
	go i.stderr.Run(opts.Identity, i.activity, nil, opts.Hooks.Capture, opts.emit)
	if startErr == nil {
		startErr = i.start(opts)
	} else {
		opts.emit("start-failed")
	}
	return finishInvocation(i, launchPlan, startErr, opts)
}

// prepareLaunchPlan runs the fresh preflight inside the armed budget and then
// constructs the one unstarted provider command from the plan it returns.
// Nothing is bound before preflight, so a provider update between admission
// and launch is resolved by the preflight rather than by a stale binding.
func prepareLaunchPlan(i *invocation, request *taskspec.TaskRecord, plan Plan, opts Options, allowRuntimeRefresh bool) (Plan, error) {
	launchPlan := plan
	_, startErr := i.prepareLaunchFiles(plan)
	clock := opts.clock()
	i.started = clock.Now()
	budget, budgetErr := request.ExecutionBudget()
	if budgetErr != nil {
		return launchPlan, errors.Join(startErr, budgetErr)
	}
	deadline, deadlineErr := budgetctx.Deadline(budget, i.started, opts.Deadline)
	// Retain the admitted mode and arm its owner even when refusing a
	// conflicting enclosing deadline; finalization still needs that owner.
	startErr = errors.Join(startErr, deadlineErr)
	i.budget = armBudgetUntil(clock, deadline, opts)
	silence, silenceErr := silencepolicy.ParseOutputSilenceTimeout(request.RequestedConfig.OutputSilenceTimeout)
	if silenceErr != nil {
		return launchPlan, errors.Join(startErr, silenceErr)
	}
	i.budget.configureOutputSilence(silence)
	if silence > 0 {
		i.activity = i.budget.outputActivity
	}
	opts.emit("start-entry")
	if startErr != nil {
		return launchPlan, startErr
	}
	if err := opts.validateProject(i.budget.workContext); err != nil {
		return launchPlan, err
	}
	refreshedPlan, preflightErr := opts.preflight(i.budget, plan)
	if preflightErr != nil {
		return launchPlan, preflightErr
	}
	if err := opts.validateProject(i.budget.workContext); err != nil {
		return launchPlan, err
	}
	if err := launchcheck.Preflight(plan, refreshedPlan); err != nil {
		return launchPlan, err
	}
	environment, err := commandenv.Prepare(i.budget.workContext, commandenv.Select(refreshedPlan, i.inherited), opts.PrepareEnvironment)
	if err != nil {
		return launchPlan, err
	}
	if err := i.prepareCommand(refreshedPlan, allowRuntimeRefresh, environment); err != nil {
		return launchPlan, err
	}
	// The constructed command makes the refreshed plan authoritative. A
	// refusal keeps the admitted plan available for sealing.
	return refreshedPlan, nil
}

func finishInvocation(i *invocation, plan Plan, startErr error, opts Options) (result outcome.Result) {
	parentErr := i.closeParents(startErr, opts)
	if i.commandStarted {
		result.ReceiptError = recordStart(i.td, i, plan, opts)
		result.Error = startErr
	}
	if i.interaction != nil {
		i.interaction.alerts = opts.alerts()
		i.interaction.start(i.budget, opts.clock(), startErr)
	}
	result.Error = errors.Join(result.Error, parentErr, i.finishCaptures(opts))
	if i.interaction == nil {
		i.budget.complete(opts)
	}
	if opts.Identity != nil {
		result.ReceiptError = errors.Join(result.ReceiptError, opts.Identity.Complete())
	}
	result.Error = errors.Join(result.Error, i.stdout.CloseObserver())
	i.budget.complete(opts)
	if opts.Lifetime != nil {
		// A lifetime-backed budget stop must finish its termination handshake
		// before CloseTask can close the same private control channel.
		result.StopError = i.budget.await()
		result.Error = errors.Join(result.Error, opts.Lifetime.CloseTask(context.Background()))
	}
	if i.interaction.userChannel() {
		result.Error = errors.Join(result.Error, i.td.SealInteraction())
	}
	if result.Error == nil {
		// Budget completion cancels observation work, not finalization custody.
		result.Error = opts.validateProject(context.WithoutCancel(i.budget.workContext))
	}
	if result.Error == nil {
		result.Outcome, result.CleanupError, result.Error = sealAndPublish(i.td, i, plan, startErr, opts)
	}
	if opts.Lifetime == nil {
		// Historical supervisor-only stopping retains its independent observation
		// path and does not delay publication.
		result.StopError = i.budget.await()
	}
	return result
}

func validatePlan(td *taskdir.TaskDir, permit *taskdir.StartPermit, p Plan, allowRuntimeRefresh bool) error {
	if td == nil || permit == nil || permit.TaskID() != td.TaskID {
		return task.ErrInvalidPermit
	}
	if err := launchcheck.Runtime(p); err != nil {
		return err
	}
	req, meta, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	// The caller cannot bypass a pending admission by clearing its plan marker.
	if p.RuntimePreflightSHA256 != meta.RuntimePreflightSHA256 {
		return taskfault.ErrIdentityMismatch
	}
	guard, err := permit.Record()
	if err != nil {
		return err
	}
	if err := launchcheck.Permit(guard, req, meta); err != nil {
		return err
	}
	return launchcheck.Match(p, req, meta, allowRuntimeRefresh)
}

func prepareInvocation(td *taskdir.TaskDir) (*invocation, error) {
	stdin, err := td.OpenBriefForExecution()
	if err != nil {
		return nil, err
	}
	stdout, err := capture.New(td, "stdout")
	if err != nil {
		return nil, errors.Join(err, stdin.Close())
	}
	stderr, err := capture.New(td, "stderr")
	if err != nil {
		return nil, errors.Join(err, stdin.Close(), stdout.Discard())
	}
	return &invocation{td: td, stdin: stdin, stdout: stdout, stderr: stderr, wait: make(chan error, 1)}, nil
}

func (i *invocation) discard() error {
	return errors.Join(i.stdin.Close(), i.stdout.Discard(), i.stderr.Discard())
}

// prepareCommand constructs the one unstarted provider command for the plan
// returned by fresh preflight. The installed executable runs directly at its
// resolved absolute path; the OS performs any shebang handling. There is no
// copy, view, byte verification, or fallback.
func (i *invocation) prepareCommand(plan Plan, allowRuntimeRefresh bool, environment []string) error {
	request, meta, err := i.td.PreparedRecords()
	if err != nil {
		return err
	}
	if err = launchcheck.Runtime(plan); err != nil {
		return err
	}
	if err = launchcheck.Match(plan, request, meta, allowRuntimeRefresh); err != nil {
		return err
	}
	arguments, err := i.launchArgumentsFor(plan)
	if err != nil {
		return err
	}
	cmd := exec.Command(plan.Executable, arguments...)
	cmd.Dir, cmd.Env = plan.Directory, environment
	cmd.Stdin, cmd.Stdout, cmd.Stderr = i.stdin, i.stdout.Writer(), i.stderr.Writer()
	i.cmd = cmd
	return nil
}

func (i *invocation) launchArgumentsFor(plan Plan) ([]string, error) {
	if !i.launchFilesPrepared {
		if _, err := i.prepareLaunchFiles(plan); err != nil {
			return nil, err
		}
	}
	if !slices.Equal(plan.Arguments, i.launchDeclaration) {
		return nil, taskfault.ErrIdentityMismatch
	}
	return append([]string(nil), i.launchArguments...), nil
}

func (i *invocation) prepareLaunchFiles(plan Plan) ([]string, error) {
	if i.launchFilesPrepared {
		return nil, task.ErrEvidenceFault
	}
	i.launchFilesPrepared = true
	i.launchDeclaration = slices.Clone(plan.Arguments)
	arguments, err := i.td.PrepareLaunchFiles(plan.Arguments)
	if err != nil {
		return nil, err
	}
	i.launchArguments = append([]string(nil), arguments...)
	return arguments, nil
}

func (i *invocation) start(opts Options) error {
	nativeStart := func() error {
		err := opts.start(i.cmd)
		i.commandStarted = err == nil
		return err
	}
	start := nativeStart
	if opts.project != nil {
		start = func() error {
			return opts.project.WithProjectDirectory(i.budget.workContext, func(directory *os.File, launch taskconnector.ProjectLaunchContext) error {
				lifetime, supported := opts.Lifetime.(ProjectLifetime)
				if !supported {
					return task.ErrInvalidPermit
				}
				return lifetime.StartProjectCommand(i.cmd, directory, launch, nativeStart)
			})
		}
	} else if opts.Lifetime != nil {
		start = func() error { return opts.Lifetime.StartCommand(i.cmd, nativeStart) }
	}
	err := i.budget.authorizeAndStart(opts, start)
	if i.commandStarted {
		i.budget.providerStarted()
		opts.emit("started")
		go func() {
			waitErr := opts.wait(i.cmd)
			i.budget.providerWaited(opts)
			opts.emit("wait-completed")
			i.wait <- waitErr
		}()
	} else {
		opts.emit("start-failed")
		if err == nil {
			err = task.ErrEvidenceFault
		}
	}
	return err
}

func recordStart(td *taskdir.TaskDir, i *invocation, plan Plan, opts Options) error {
	now := opts.clock().Now()
	err := td.RecordStartedWithIdentity(now.Sub(i.started).Nanoseconds(), plan.ProviderRuntime)
	if err == nil {
		opts.emit("started-receipt")
	}
	return err
}

func (i *invocation) closeParents(startErr error, opts Options) error {
	var diagnosticErr error
	if startErr != nil {
		_, diagnosticErr = fmt.Fprintln(i.stderr.Writer(), startErr.Error())
	}
	parentErr := errors.Join(i.stdin.Close(), i.stdout.Writer().Close(), i.stderr.Writer().Close())
	opts.emit("parent-fds-closed")
	return errors.Join(diagnosticErr, parentErr)
}

func (i *invocation) finishCaptures(opts Options) error {
	var waitErr error
	if i.commandStarted {
		waitErr = <-i.wait
	}
	// The lifetime owner requires that no other child of this runner is left.
	opts.alerts().Stop()
	var lifetimeErr error
	if i.commandStarted && opts.Lifetime != nil {
		lifetimeErr = opts.Lifetime.FinishCommand(context.Background(), i.cmd)
	}
	stdoutErr, stderrErr := i.stdout.Wait(), i.stderr.Wait()
	return errors.Join(processresult.WaitError(waitErr), lifetimeErr, stdoutErr, stderrErr)
}

func sealAndPublish(td *taskdir.TaskDir, i *invocation, plan Plan, startErr error, opts Options) (*taskoutcome.OutcomeRecord, error, error) {
	diagnostic := ""
	if i.interaction != nil && opts.Identity != nil {
		diagnostic = i.interaction.completionDiagnostic()
	}
	var state *os.ProcessState
	if startErr == nil {
		state = i.cmd.ProcessState
	}
	invocationState, exitCode, diagnostic, dispositionErr := processresult.Disposition(state, startErr, diagnostic)
	if dispositionErr != nil {
		return nil, nil, dispositionErr
	}
	switch i.budget.expiredLimit() {
	case silencepolicy.StopCauseOutputSilence:
		diagnostic = "provider output silence timeout"
	case blockedCause:
		diagnostic = "provider neither went on nor closed in time"
	}
	if err := td.ImportOutputArtifacts(); err != nil {
		return nil, nil, err
	}
	identity := plan.ProviderRuntime
	if startErr != nil {
		// A failed preflight, command construction, or Start has no confirmed
		// provider launch.
		// Do not carry an untrusted historical identity into terminal evidence.
		identity = launchstamp.ProviderRuntimeIdentity{}
	}
	if _, err := td.SealWithIdentity(invocationState, exitCode, diagnostic, plan.Predicate, identity); err != nil {
		return nil, nil, err
	}
	opts.emit("sealed")
	out, cleanup, err := td.Finalize(plan.Predicate)
	if out != nil {
		opts.emit("published")
	}
	return out, cleanup, err
}
