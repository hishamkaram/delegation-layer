package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/commandclose"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/nativecallbacks"

	"github.com/hishamkaram/delegation-layer/internal/app/commandhelp"
	"github.com/hishamkaram/delegation-layer/internal/app/presentation"
	"github.com/hishamkaram/delegation-layer/internal/app/storeaccess"

	connectorguards "github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector"
	commandroute "github.com/hishamkaram/delegation-layer/internal/app/commandparser/route"
	"github.com/hishamkaram/delegation-layer/internal/app/contextfeatures"
	"github.com/hishamkaram/delegation-layer/internal/app/filesystemcommand"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorlaunchscope "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	installedcontrolowner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/controlowner"
	taskresourcegate "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	"github.com/hishamkaram/delegation-layer/internal/app/providerview"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/execution"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Dependencies is the explicit composition boundary for production and the
// hermetic acceptance harness. Production leaves hooks and profile selection at
// their safe defaults; acceptance supplies a compiled finite profile directly.
type Dependencies struct {
	Gateway *gatewayoptions.Dependencies
	// ReportDiagnostic is invocation-scoped; nil preserves CLI logging.
	ReportDiagnostic func(error)
	remoteRootPin    *taskdir.RootPin
	// TeamCatalogPath and Input are explicit command-edge dependencies. An empty
	// catalog path is resolved from the captured user environment only on demand.
	TeamCatalogPath string
	Input           io.Reader
	// Catalog is the immutable provider composition for this command. When it
	// is empty, normalized constructs the production catalog once.
	Catalog                     commonprovider.Catalog
	PrepareProfile              PrepareProfile
	PrepareCandidate            providercandidate.PrepareCandidate
	PredicateRegistry           func() predicate.Registry
	SupervisorOptions           pueue.Options
	InitialSupervisorExecutable string
	RunnerExecutable            string
	PublisherVersion            string
	ExecutionHooks              execution.Hooks
	// ResourceChecker checks fresh dispatch and continue admissions. Nil
	// selects the native checker; fixtures inject a deterministic one.
	ResourceChecker taskresourcegate.ResourceChecker
	// Environment is the caller's launch-context snapshot. Nil means it was
	// not captured yet: the first command entrypoint captures os.Environ once
	// and every later consumer reads that snapshot. A nonnil empty slice is an
	// explicit empty environment and is kept.
	Environment      []string
	invocationSource *infrastructurehost.Invocation
	// ownerRouting is an immutable command composition choice. Nil selects
	// native routing; component tests can lend their existing lifecycle owner.
	ownerRouting       supervisorconfiguration.OwnerRouting
	useCatalogExisting bool
}

// withCapturedEnvironment binds actual invocation provenance before selecting
// the launch environment. Dependency copies retain that immutable observation,
// including a lazy capture error; launch scopes never replace its authority.
func (d Dependencies) withCapturedEnvironment() Dependencies {
	return d.withCapturedEnvironmentContext(context.Background())
}

func (d Dependencies) withCapturedEnvironmentContext(ctx context.Context) Dependencies {
	if d.invocationSource == nil {
		d.invocationSource = infrastructurehost.CaptureInvocation(ctx)
	}
	if d.Environment == nil {
		d.Environment = os.Environ()
	}
	return d
}

// storeDependencies is the narrow composition passed to read-only task-store
// commands. Profile selection, runner resolution, and supervisor mutation
// options remain outside this boundary. environment is a read-only copy of the
// command's captured launch scope, with the same nil and empty meaning.
type storeDependencies struct {
	reportDiagnostic  func(error)
	remoteRootPin     *taskdir.RootPin
	predicateRegistry func() predicate.Registry
	catalog           commonprovider.Catalog
	supervisorOptions pueue.Options
	supervisorLookup  installation.ExecutableLookup
	runnerExecutable  string
	environment       []string
	invocationSource  *infrastructurehost.Invocation
	ownerRouting      supervisorconfiguration.OwnerRouting
	observeSupervisor bool
}

func (d Dependencies) storeDependencies() storeDependencies {
	registry := d.PredicateRegistry
	if registry == nil && !d.Catalog.IsZero() {
		registry = d.Catalog.Registry
	}
	return storeDependencies{
		reportDiagnostic:  d.ReportDiagnostic,
		predicateRegistry: registry,
		remoteRootPin:     d.remoteRootPin,
		catalog:           d.Catalog,
		supervisorOptions: d.supervisorControlScope(),
		supervisorLookup:  d.supervisorLookup(),
		runnerExecutable:  d.RunnerExecutable,
		environment:       slices.Clone(d.Environment),
		invocationSource:  d.invocationSource,
		ownerRouting:      d.ownerRouting,
		observeSupervisor: true,
	}
}

// supervisorControlScope binds supervisor control for observation and stop
// commands to this composition's captured launch scope. An uncaptured
// composition keeps pueue's standalone per-invocation default.
func (d Dependencies) supervisorControlScope() pueue.Options {
	if d.ReportDiagnostic != nil {
		d.SupervisorOptions.ReportDiagnostic = d.ReportDiagnostic
	}
	if d.Environment == nil {
		return d.SupervisorOptions
	}
	return supervisorlaunchscope.OptionsForEnvironment(d.SupervisorOptions, d.Environment)
}

// supervisorLookup locates an unbound supervisor pair in this composition's
// launch scope.
func (d Dependencies) supervisorLookup() installation.ExecutableLookup {
	return installation.ExecutableLookup{InitialExecutable: d.InitialSupervisorExecutable, Environment: slices.Clone(d.Environment)}
}

func (d Dependencies) normalized() Dependencies {
	if d.Catalog.IsZero() {
		d.Catalog = nativecatalog.New()
	}
	if d.PrepareCandidate == nil {
		if d.PrepareProfile != nil {
			d.PrepareCandidate = providercandidate.ReadyCandidate(d.PrepareProfile)
		} else {
			d.PrepareCandidate = d.Catalog.Candidate
			d.useCatalogExisting = true
		}
	}
	if d.PredicateRegistry == nil {
		d.PredicateRegistry = d.Catalog.Registry
	}
	if d.PublisherVersion == "" {
		d.PublisherVersion = defaultPublisher
	}
	if d.SupervisorOptions.ControlOwnerExecutable == "" {
		d.SupervisorOptions.ControlOwnerExecutable = installedcontrolowner.DiscoverControlOwnerExecutable(d.RunnerExecutable)
	}
	if d.ReportDiagnostic != nil {
		d.SupervisorOptions.ReportDiagnostic = d.ReportDiagnostic
	}
	d.SupervisorOptions = nativecallbacks.WithReporter(d.ReportDiagnostic).ApplyTo(d.SupervisorOptions)
	return d
}

// Run parses and executes one public delegate command.
func Run(args []string, stdout, stderr io.Writer, deps Dependencies) int {
	if code, handled := isolatedcmd.RunOwnerMode(args); handled {
		return code
	}
	deps = deps.withCapturedEnvironment()
	parsed, err := ParseArguments(args)
	if err != nil {
		return commandhelp.UsageError(args, stderr, err)
	}
	if parsed.Command == "help" {
		return commandhelp.Present(parsed.HelpPath, stdout, stderr)
	}
	if parsed.Command == "upgrade" {
		return installCommand(context.Background(), parsed, deps, stdout, stderr)
	}
	if code, handled := runInspectionCommand(parsed, deps, stdout, stderr); handled {
		return code
	}
	if parsed.Command == "filesystem" {
		return filesystemcommand.Run(context.Background(), parsed.Values, deps.Input, stdout)
	}
	if parsed.Command == "gateway" {
		return runGatewayCLI(context.Background(), parsed, deps, stdout, stderr)
	}
	if commandroute.IsRemoteCommand(parsed.Values) {
		return runRemoteCLI(parsed, deps, stdout, stderr)
	}
	if parsed.Command == "teams" {
		return teamcommand.Run(parsed.Values, deps.teamSource(context.Background()), deps.Input, stdout, stderr)
	}
	if parsed.Command == "tasks" {
		return presentCommandResult(parsed, tasksCommandContext(context.Background(), parsed, deps.normalized()), stdout, stderr)
	}

	return executeLocal(parsed, deps, stdout, stderr)
}

func executeLocal(parsed Arguments, deps Dependencies, stdout, stderr io.Writer) int {
	normalized := deps
	if parsed.Command != "schedule" {
		normalized = deps.normalized()
	}
	var result commandResult
	if parsed.Command == "scheduler" {
		result = runSchedulerCommand(context.Background(), parsed, normalized, stderr)
	} else {
		result = runCommand(parsed, normalized)
	}
	if parsed.Command == "context" && parsed.Connector.Action == "inspect" && result.code == 0 {
		contextfeatures.Project(&result.response, parsed.Connector.IncludeNativeFeatures)
	}
	return presentCommandResult(parsed, result, stdout, stderr)
}

func runInspectionCommand(a Arguments, deps Dependencies, stdout, stderr io.Writer) (int, bool) {
	switch a.Command {
	case "version":
		if _, err := fmt.Fprintf(stdout, "delegate %s\n", deps.normalized().PublisherVersion); err != nil {
			return 1, true
		}
		return 0, true
	case "doctor":
		return runDoctor(a, deps.normalized(), stdout, stderr), true
	case "providers":
		return providerview.Run(a.JSON, stdout, stderr, deps.normalized().Catalog), true
	case "capabilities":
		return capabilityview.Run(a.JSON, stdout, stderr, deps.normalized().Catalog, a.Provider), true
	case "models":
		return runModels(a, stdout, deps.normalized()), true
	case "attach":
		if a.OwnsTerminal() {
			return commandoutput.CLIError(stderr, errors.New("attach shows a conversation only from the delegate command itself; add --json"), 2), true
		}
		deps = deps.normalized()
		return attachcommand.Run(context.Background(), a.Values, deps.Catalog, deps.PredicateRegistry(), deps.Input, stdout, stderr), true
	default:
		return 0, false
	}
}

// RunContext supplies caller cancellation for scheduler hosting, Gateway and
// task-history maintenance commands. Task invocations already owned by
// Delegate settle independently.
func RunContext(ctx context.Context, args []string, stdout, stderr io.Writer, deps Dependencies) int {
	parsed, err := ParseArguments(args)
	if err != nil {
		return commandhelp.UsageError(args, stderr, err)
	}
	if parsed.Command == "help" {
		return commandhelp.Present(parsed.HelpPath, stdout, stderr)
	}
	if parsed.Command == "filesystem" {
		return filesystemcommand.Run(ctx, parsed.Values, deps.Input, stdout)
	}
	if parsed.Command == "upgrade" {
		return installCommand(ctx, parsed, deps, stdout, stderr)
	}
	if parsed.Command == "task-read" || parsed.Command == "native-read" {
		normalized := deps.withCapturedEnvironmentContext(ctx).normalized()
		var result commandResult
		if parsed.Command == "task-read" {
			result = taskReadCommandContext(ctx, parsed, normalized)
		} else {
			result = nativeReadCommandContext(ctx, parsed, normalized)
		}
		return presentCommandResult(parsed, result, stdout, stderr)
	}
	if parsed.Command == "gateway" {
		return runGatewayCLI(ctx, parsed, deps.withCapturedEnvironmentContext(ctx), stdout, stderr)
	}
	if parsed.Command == "tasks" {
		return presentCommandResult(parsed, tasksCommandContext(ctx, parsed, deps.withCapturedEnvironmentContext(ctx).normalized()), stdout, stderr)
	}
	if parsed.Command != "scheduler" {
		return commandoutput.CLIError(stderr, errors.New("context execution requires a scheduler command"), 2)
	}
	result := runSchedulerCommand(ctx, parsed, deps.withCapturedEnvironmentContext(ctx).normalized(), stderr)
	return presentCommandResult(parsed, result, stdout, stderr)
}

func presentCommandResult(parsed Arguments, result commandResult, stdout, stderr io.Writer) int {
	return presentation.Write(parsed.Values, presentation.Outcome{Response: result.response, Code: result.code, Err: result.err, ConnectorOutput: result.connectorOutput}, stdout, stderr)
}

func runCommand(a Arguments, deps Dependencies) commandResult {
	if connectorguards.UsesControl(a.Values) {
		return runCommandContext(context.Background(), a, deps)
	}
	return runLegacyCommand(a, deps)
}

func runLegacyCommand(a Arguments, deps Dependencies) commandResult {
	if a.Command == "task-read" || a.Command == "native-read" {
		return runNativeReadContext(context.Background(), a, deps)
	}
	if a.Command == "alerts" {
		return alertsCommand(a, deps.storeDependencies())
	}
	return runLocalCommand(a, deps)
}

func runLocalCommand(a Arguments, deps Dependencies) commandResult {
	switch a.Command {
	case "dispatch":
		return dispatch(a, deps)
	case "preflight":
		return preflight(a, deps)
	case "continue":
		return continueTask(a, deps)
	case "wait":
		return waitTasks(a, deps.storeDependencies())
	case "status":
		return status(a, deps)
	case "collect":
		return collectCommand(context.Background(), a, deps)
	case "recheck":
		return recheck(a, deps.storeDependencies())
	case "cancel":
		return cancel(a, deps)
	case "reply", "steer", "events":
		return interactionCommand(a, deps.storeDependencies())
	case "logs":
		return logs(a, deps.storeDependencies())
	case "supervisor", "settle":
		return supervisorMaintenanceCommand(a, deps)
	case "workspace":
		return workspaceCommand(a, deps)
	case "checkpoint":
		return checkpointCommand(a, deps)
	case "schedule":
		return scheduleCommandWithTeams(a, deps)
	default:
		return commandResult{response: controlresponse.New(a.Command), code: 2, err: fmt.Errorf("unknown command %q", a.Command)}
	}
}

func (d storeDependencies) registry() predicate.Registry {
	if d.predicateRegistry != nil {
		return d.predicateRegistry()
	}
	return nativecatalog.Predicates()
}

func (d storeDependencies) providerCatalog() commonprovider.Catalog {
	if d.catalog.IsZero() {
		return nativecatalog.New()
	}
	return d.catalog
}

func openStore(root string, deps storeDependencies, create bool) (*taskdir.Store, error) {
	return openStoreContext(context.Background(), root, deps, create)
}

func openStoreContext(ctx context.Context, root string, deps storeDependencies, create bool) (*taskdir.Store, error) {
	return storeaccess.Open(ctx, root, deps.registry, deps.remoteRootPin, create)
}

func mergeCommandClose(result *commandResult, closeFn func() error) {
	result.response, result.code, result.err = commandclose.Merge(result.response, result.code, result.err, closeFn)
}
