package commandparser

import (
	"flag"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/filesystem"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/gateway"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/nativeread"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/prune"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/reads"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/taskquery"

	remote "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote"
	remotedispatch "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/dispatch"
	remotelogs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote/logs"

	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/alerts"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/attach"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/doctor"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/nativeaccess"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/schedule"
	teamargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/teams"
	upgradeflags "github.com/hishamkaram/delegation-layer/internal/app/commandparser/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/wait"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/workspace"
)

// The CLI owns concrete Arguments bindings and semantic validation. The pure
// command package owns syntax/help; neither exports private runtime authority.
type commandSpec = command.Spec[argumentParser]

func commandTree() commandSpec {
	leaf := command.Leaf[argumentParser]
	return commandSpec{Register: argumentFlags(registerGlobalFlags), Notes: "\nTask results keep admission, liveness and publication independent.\n", Summary: "Manage bounded agent tasks and their evidence", Children: []commandSpec{
		{Name: "upgrade", Summary: "Apply an installation update and restore active services", Register: valueFlags(upgradeflags.Register), Notes: "\nBy default a verified update cancels running and queued tasks. Use --ask to decide before work pauses or --set-default wait to let tasks finish.\n", ExitNotes: "  3 action or recovery is pending. Inspect upgrade --status.\n"},
		gateway.Spec(valueFlags(gateway.Register)),
		filesystem.Spec[argumentParser](),
		taskquery.Spec(valueFlags(taskquery.Register)),
		nativeread.Spec(valueFlags(nativeread.Register)),
		withFlags(commandSpec{Name: "tui", Summary: "Open the terminal workbench", Operands: "", Example: []string{"delegate", "tui"}, Notes: "\nRequires terminal stdin and stdout. Closing the workbench does not cancel admitted tasks or stop the independent scheduler host.\n", ExitNotes: "  3 forced exit with unresolved operations; signals use 128 + signal.\n"}, registerGlobalFlags),
		{Name: "context", Summary: "Inspect or explicitly upgrade connector context", Children: []commandSpec{leaf("inspect", "Passively inspect pinned root and project", ""), leaf("initialize", "Create-only connector state without starting a supervisor", ""), leaf("enable-connector", "Explicit offline one-way root upgrade", "")}},
		{Name: "resolve", Summary: "Passively resolve an immutable task or explicitly fence/recover it", Operands: "TASK_ID"},
		{Name: "result", Summary: "Read or save verified committed results", Children: []commandSpec{leaf("read", "Verify complete result before returning a range", "TASK_ID"), leaf("save", "Save a verified ordinary result without overwriting", "TASK_ID")}},
		{Name: "origin", Summary: "Explicit local origin recovery administration", Children: []commandSpec{leaf("barrier", "Close a fresh generation under root exclusion", ""), leaf("inventory", "Read canonical origin membership", ""), leaf("reopen", "Reopen only with current complete inventory proof", "")}},
		{Name: "dispatch", Summary: "Admit one supervised provider task", ExitNotes: "  3 managed workspace admission pending, or remote acceptance/connectivity uncertain. Inspect the same task/reference before another admission.\n  4 returned remote task outcome is rejected.\n", Operands: "", Notes: "\nRequired: --budget DURATION|unlimited; --brief FILE; --cwd ABS or --workspace ID; --provider ID, --auto, or an explicit Team/member.\nRemote dispatch requires --device, --provider, --brief and exactly one of --remote-cwd or --input-manifest.\nProvider/model discovery is advisory; requested values are never silently substituted.\n", Example: []string{"delegate", "dispatch", "--provider", "codex:exec", "--brief", "/path/review.md", "--cwd", "/path/repository", "--budget", "30m", "--json"}},
		{Name: "continue", Summary: "Continue a task through its exact recorded session", ExitNotes: "  3 managed workspace preparation pending; inspect the acknowledged workspace before another continuation.\n", Operands: "", Notes: "\nRequired: --task TASK_ID and --budget DURATION|unlimited. The follow-up brief is optional. Continuation uses the predecessor's exact recorded session and inherited permissions.\n", Example: []string{"delegate", "continue", "--task", "TASK_ID", "--budget", "10m", "--json"}},
		{Name: "status", Summary: "Inspect task evidence and current supervisor state", Operands: "TASK_ID", ExitNotes: "  3 remote connectivity/observation uncertain; inspect the recorded reference, not a new launch.\n  4 returned remote task outcome is rejected.\n"},
		{Name: "collect", Summary: "Collect a result, with an optional finite watch", Operands: "TASK_ID", ExitNotes: "  3 finite watch expired or result pending; 4 published result rejected.\n"},
		{Name: "settle", Summary: "Prepare or confirm exact human permission for supervisor maintenance", Operands: "ID", Notes: "\nUse --kind inspection for an inspection operation; task is the default. Use --prepare first. A human must review this exact resource, challenge and effects before --confirm CHALLENGE. Native execution remains unknown; scheduler, resource, session, workspace, custody and deletion claims remain held. No retry or continuation is authorized.\n"},
		prune.Spec[argumentParser](),
		{Name: "recheck", Summary: "Reassess an eligible rejected local result", Operands: "TASK_ID", ExitNotes: "  4 evidence remains rejected; no recovered answer was established.\n"},
		{Name: "cancel", Summary: "Request an explicit task stop", Operands: "TASK_ID", ExitNotes: "  3 remote control/connectivity uncertain; preserve acknowledged control IDs and reconcile the same reference.\n  4 returned remote task outcome is rejected.\n"},
		{Name: "logs", Summary: "Inspect validated output descriptors or remote log ranges", Operands: "TASK_ID", ExitNotes: "  3 remote log observation/transfer pending or unavailable; no final result is implied.\n"},
		{Name: "reply", Summary: "Answer a native clarification request", ExitNotes: "  3 remote control/connectivity uncertain; preserve the message ID and inspect its delivery.\n", Operands: "TASK_ID", Notes: "\nRequired: TASK_ID, --request ID, --id MESSAGE_ID and exactly one of --answers FILE, --decline or --cancel.\n\nThe answers file maps each question ID to a list of answers. Leave out an optional question to skip it. --decline and --cancel need a dismissible request, and the provider may then end its turn; skipping every optional question lets it go on.\n", Example: []string{"delegate", "reply", "TASK_ID", "--request", "REQUEST_ID", "--answers", "/path/answers.json", "--id", "MESSAGE_ID", "--json"}},
		{Name: "steer", Summary: "Send guidance to a supported active turn", ExitNotes: "  3 remote control/connectivity uncertain; preserve the message ID and inspect its delivery.\n", Operands: "TASK_ID", Notes: "\nRequired: TASK_ID, --brief FILE and --id MESSAGE_ID.\n", Example: []string{"delegate", "steer", "TASK_ID", "--brief", "/path/guidance.md", "--id", "MESSAGE_ID", "--json"}},
		{Name: "events", Summary: "Read bounded interaction events", Operands: "TASK_ID", ExitNotes: "  3 finite watch found no new events, or remote connectivity is uncertain; inspect the response.\n  4 returned remote task outcome is rejected.\n"},
		{Name: "wait", ExitNotes: "  3 finite watch expired with no matching terminal evidence.\n", Summary: "Passively wait for any or all task results", Operands: "TASK_ID...", Notes: "\nRequired: one or more separate local TASK_ID arguments. Watch is finite; undetermined liveness alone is not terminal evidence.\n", Example: []string{"delegate", "wait", "--any", "--watch", "5m", "TASK_ID", "--json"}, Register: func(fs *flag.FlagSet, p *argumentParser) error {
			wait.Register(fs, &p.arguments.Values, &p.anyMode)
			return nil
		}},
		attach.Spec(valueFlags(attach.Register)),
		withFlags(commandSpec{Name: "doctor", Summary: "Observe installation and static readiness", Notes: "\nOptional provider checks require --provider ID and --cwd ABS together. --model, --effort and --review-target require that pair. No provider turn is launched.\n", Example: []string{"delegate", "doctor", "--json"}}, func(fs *flag.FlagSet, a *Arguments) { doctor.Register(fs, &a.Values) }),
		{Name: "preflight", Summary: "Explicitly check one provider without creating a task", Operands: "", Notes: "\nRequired: --provider ID, --cwd ABS and --budget DURATION|unlimited. This explicit check can launch the selected provider, but creates no task.\n", Example: []string{"delegate", "preflight", "--provider", "codex:exec", "--cwd", "/path/repository", "--budget", "1m", "--json"}},
		leaf("providers", "List supported provider profiles", ""),
		{Name: "capabilities", Summary: "Inspect provider capabilities", Notes: "\nRequired: --provider ID. This reads the compiled contract without probing the provider.\n", Example: []string{"delegate", "capabilities", "--provider", "codex:exec", "--json"}},
		{Name: "models", Summary: "Discover advisory provider models and effort levels", Notes: "\nRequired: --provider ID. Optional --cwd ABS selects the native inspection context. Discovery is advisory and creates no task.\n", Example: []string{"delegate", "models", "--provider", "codex:exec", "--json"}},
		{Name: "supervisor", AllowActionAfterSeparator: true, Summary: "Inspect and explicitly maintain the private supervisor", Children: []commandSpec{
			{Name: "status", Summary: "Inspect supervisor state or dated restart custody", Notes: "\n--upgrade-predecessor OP observes only the retained upgrade predecessor prefix. It never advances the operation or proves readiness.\n"}, leaf("migrate", "Migrate a legacy supervisor explicitly", ""), {Name: "restart", Summary: "Restart a quiescent private runtime from its exact startup", Notes: "\nRequires --from-startup from supervisor status --runtime-restart. Run from a prepared persistent user context; on macOS, Delegate starts the runtime in the GUI login session when one exists. Repeat only the same token to reconcile an accepted handoff.\n", ExitNotes: "  3 restart is blocked or pending; no provider task is launched.\n"}, {Name: "ensure-owner", Summary: "Prepare or hand over the private supervisor", Operands: "", Notes: "\nRun from a persistent user context outside task-owned scope; on macOS, Delegate starts a new owner in the GUI login session when one exists. Plain ensure drains existing work before handing the queue to the installed pair. Before installation use --prepare-upgrade; afterward use --complete-upgrade OP from its response. Use --abandon-upgrade OP to release an interrupted preparation only while installation remains unauthorized. --refresh-owner alone refreshes only the helper.\n", ExitNotes: "  3 upgrade is draining or pending; preserve its exact operation and follow next_action.\n"}, {Name: "stop-owner", Summary: "Stop infrastructure serving without cancelling tasks", ExitNotes: "  3 owner is busy; stop was refused and tasks were not cancelled.\n"},
		}},
		{Name: "workspace", AllowActionAfterSeparator: true, Register: registerWorkspaceParserFlags, Summary: "Inspect and control managed Git workspaces", Children: []commandSpec{
			leaf("list", "List managed workspaces", ""), {Name: "status", Summary: "Observe a workspace or acknowledged operation", Operands: "WORKSPACE_ID", ExitNotes: "  3 workspace operation/observation pending; inspect the selected workspace and acknowledged operation before retrying.\n"}, {Name: "exec", Summary: "Run explicit argv within a managed workspace", ExitNotes: "  3 workspace operation pending; inspect its acknowledged operation before another exec.\n", Operands: "WORKSPACE_ID -- COMMAND ARGS...", Notes: "\nPass each command argument separately after --. No shell expansion is performed.\n", Example: []string{"delegate", "workspace", "exec", "WORKSPACE_ID", "--budget", "5m", "--", "go", "test", "./..."}}, {Name: "release", Summary: "Release a managed checkout", Operands: "WORKSPACE_ID", ExitNotes: "  3 workspace operation/observation pending; inspect the selected workspace and acknowledged operation before retrying.\n"}, {Name: "forget", Summary: "Forget an eligible managed workspace", Operands: "WORKSPACE_ID", ExitNotes: "  3 workspace operation/observation pending; inspect the selected workspace and acknowledged operation before retrying.\n"},
		}},
		{Name: "checkpoint", AllowActionAfterSeparator: true, Register: func(fs *flag.FlagSet, p *argumentParser) error {
			checkpoint.Register(fs, &p.arguments.Values, &p.watch)
			return nil
		}, Summary: "Manage Git content checkpoints", Children: []commandSpec{
			{Name: "create", Summary: "Capture one explicit Git target", ExitNotes: "  3 no final creation receipt; inspect reason_code, next_action and any acknowledged ID. Do not assume creation completed.\n", Operands: "", Notes: "\nRequired: exactly one of --cwd ABS or --workspace ID.\n", Example: []string{"delegate", "checkpoint", "create", "--cwd", "/path/repository", "--json"}}, {Name: "status", Summary: "Observe checkpoint evidence", Operands: "CHECKPOINT_ID", ExitNotes: "  3 checkpoint observation pending; watch the same acknowledged checkpoint/operation.\n"}, leaf("list", "List checkpoints", ""), {Name: "remove", Summary: "Remove an eligible checkpoint", Operands: "CHECKPOINT_ID", ExitNotes: "  3 no final removal receipt; inspect reason_code, next_action and acknowledged IDs before retrying.\n"},
		}},
		{Name: "schedule", Register: valueFlags(schedule.Register), Summary: "Manage immutable recurring definitions and inspect executions", Children: schedule.Actions[argumentParser]()},
		{Name: "scheduler", AllowActionAfterSeparator: true, Summary: "Inspect or explicitly control the independent scheduler host", Children: []commandSpec{
			{Name: "serve", Summary: "Run the independent host in this foreground terminal", ExitNotes: "  3 host shutdown/cleanup is still pending; inspect scheduler status.\n", Operands: "", Notes: "\nThis stays in the foreground. Start it in an independent terminal or tmux pane.\n"}, {Name: "status", Summary: "Inspect host readiness", ExitNotes: "  3 host readiness observation pending; inspect the response, not schedule success.\n"}, {Name: "stop", Summary: "Stop the host without cancelling admitted tasks", ExitNotes: "  3 host shutdown is pending; stop acceptance does not prove completed shutdown.\n"}, {Name: "run", Summary: "Run the foreground compatibility runtime", Operands: "", Notes: "\nThis stays in the foreground. Start it in an independent terminal or tmux pane.\n"}, {Name: "migrate", Summary: "Explicitly migrate a stopped scheduler", Operands: "", Notes: "\nStop the scheduler host before migration. Observation commands never migrate automatically.\n"},
		}},
		alerts.Spec[argumentParser](),
		{Name: "teams", Register: func(fs *flag.FlagSet, p *argumentParser) error { return teamargs.Register(fs, &p.arguments.Values) }, Summary: "Manage optional scoped Teams and explicit member selection", Children: teamargs.Actions[argumentParser]()},
		{Name: "devices", AllowActionAfterSeparator: true, Register: valueFlags(remote.Register), Summary: "Inspect configured SSH aliases and explicit trust", Children: []commandSpec{
			leaf("list", "List SSH aliases without connecting", ""), {Name: "probe", Summary: "Explicitly probe a remote installation", ExitNotes: "  3 connectivity/observation uncertain; inspect the reported probe stages.\n", Notes: "\nRequired: --device SSH_ALIAS naming an existing SSH configuration alias. This explicitly connects; browsing does not.\n", Example: []string{"delegate", "devices", "probe", "--device", "review-mac", "--json"}}, {Name: "trust", Summary: "Enroll an explicitly verified host fingerprint", ExitNotes: "  3 connectivity/enrollment uncertain; inspect trust before repeating enrollment.\n", Notes: "\nRequired: --device SSH_ALIAS and --fingerprint VERIFIED_FINGERPRINT. Independently verify the exact host key before enrollment; trust is never automatic.\n", Example: []string{"delegate", "devices", "trust", "--device", "review-mac", "--fingerprint", "SHA256:VERIFIED_FINGERPRINT", "--json"}},
		}},
		{Name: "remote", AllowActionAfterSeparator: true, Register: valueFlags(remote.Register), Summary: "Inspect origin references and control remote resources", Children: []commandSpec{
			leaf("list", "List origin-recorded remote task references", ""), {Name: "reconcile", Summary: "Reconcile an uncertain remote admission", Operands: "remote:ID", ExitNotes: "  3 remote observation/control pending or connectivity uncertain; inspect the same reference and selected scope before repeating effects.\n  4 returned remote task outcome is rejected.\n"}, {Name: "usage", Summary: "Inspect owned remote byte families", Operands: "remote:ID", ExitNotes: "  3 remote observation/control pending or connectivity uncertain; inspect the same reference and selected scope before repeating effects.\n"}, {Name: "retire", Summary: "Preview or retire selected owned bytes", Operands: "remote:ID", ExitNotes: "  3 remote observation/control pending or connectivity uncertain; inspect the same reference and selected scope before repeating effects.\n"}, {Name: "serve", Summary: "Private framed control server", Hidden: true},
		}},
		leaf("help", "Show root or command-specific help", "[COMMAND [ACTION...]]"),
		leaf("version", "Print the installed version", ""),
	}}
}

func argumentsForPath(path []string) Arguments {
	var a Arguments
	if len(path) == 0 {
		a.Command = "help"
		return a
	}
	a.Command = path[0]
	if len(path) < 2 {
		return a
	}
	switch a.Command {
	case "gateway":
		gateway.ConfigurePath(&a.Gateway, path)
	case "context", "result", "origin":
		a.Connector.Action = path[1]
	case "filesystem", "task-read", "native-read":
		reads.Configure(&a.Values, path)
	case "supervisor", "scheduler", "tasks", "alerts":
		configureMaintenancePath(&a, path[1])
	case "workspace":
		a.WorkspaceAction = path[1]
	case "checkpoint":
		a.CheckpointAction = path[1]
	case "schedule":
		a.ScheduleAction = path[1]
		if len(path) > 2 {
			a.SchedulePolicyOperation = path[2]
		}
	case "teams":
		a.TeamAction = path[1]
		if len(path) > 2 {
			a.TeamDefaultAction = path[2]
		}
	case "remote", "devices":
		a.RemoteAction = path[1]
	}
	return a
}

// configureMaintenancePath selects the action of a local maintenance group.
func configureMaintenancePath(a *Arguments, action string) {
	switch a.Command {
	case "supervisor":
		a.SupervisorAction = action
	case "scheduler":
		a.SchedulerAction = action
	case "tasks":
		a.TasksAction = action
	case "alerts":
		a.AlertsAction = action
	}
}

type argumentParser struct {
	arguments Arguments
	watch     string
	anyMode   bool
}

func valueFlags(register func(*flag.FlagSet, *commandinput.Values)) func(*flag.FlagSet, *argumentParser) error {
	return func(fs *flag.FlagSet, p *argumentParser) error { register(fs, &p.arguments.Values); return nil }
}

func argumentFlags(register func(*flag.FlagSet, *Arguments)) func(*flag.FlagSet, *argumentParser) error {
	return func(fs *flag.FlagSet, p *argumentParser) error { register(fs, &p.arguments); return nil }
}

func withFlags(s commandSpec, register func(*flag.FlagSet, *Arguments)) commandSpec {
	s.Register = argumentFlags(register)
	return s
}

func registerOrdinaryParserFlags(fs *flag.FlagSet, p *argumentParser) error {
	registerGlobalFlags(fs, &p.arguments)
	registerCommandFlags(fs, &p.arguments, &p.watch)
	switch p.arguments.Command {
	case "dispatch":
		remotedispatch.Register(fs, &p.arguments.Values)
	case "logs":
		remotelogs.Register(fs, &p.arguments.Values)
	case "collect":
		fs.StringVar(&p.arguments.OutputDirectory, "out", "", "explicit remote download directory")
	}
	nativeaccess.Register(fs, &p.arguments.Values)
	return nil
}

func registerWorkspaceParserFlags(fs *flag.FlagSet, p *argumentParser) error {
	workspace.Register(fs, &p.arguments.Values, &p.watch)
	return nil
}

func registerGlobalFlags(fs *flag.FlagSet, a *Arguments) {
	fs.StringVar(&a.Root, "root", "", "Advanced explicit state root `ABS`; omit for the configured default")
	fs.StringVar(&a.PueueConfig, "pueue-config", "", "Advanced initial supervisor configuration `ABS`")
	fs.StringVar(&a.Runner, "runner", "", "Advanced custom runner override; omit for the automatic runner (absolute path `ABS`)")
}

func (p *argumentParser) validate(fs *flag.FlagSet) error {
	a := &p.arguments
	if err := nativeaccess.Finalize(fs, &a.Values); err != nil {
		return err
	}
	if err := nativeaccess.Validate(a.Values); err != nil {
		return err
	}
	noteControlFlags(fs, a)
	switch a.Command {
	case "task-read", "native-read":
		return reads.Validate(&a.Values, fs)
	case "gateway":
		return gateway.Validate(&a.Values, fs.Args())
	case "workspace":
		return workspace.Validate(&a.Values, fs.Args(), p.watch)
	case "checkpoint":
		return checkpoint.Validate(&a.Values, fs.Args(), p.watch)
	case "schedule":
		return schedule.Validate(&a.Values, fs)
	case "teams":
		return teamargs.ValidateCommand(a.Values, fs.Args())
	case "devices", "remote":
		return remote.ValidateCommand(&a.Values, fs)
	case "upgrade":
		return upgradeflags.Validate(a.Values, fs)
	case "doctor":
		return doctor.Validate(&a.Values, fs)
	case "attach":
		return attach.Validate(&a.Values, fs.Args())
	case "wait":
		return wait.ValidateCommand(&a.Values, p.anyMode, fs.Args())
	default:
		return a.Validate(fs.Args(), p.watch)
	}
}

func commandEngine() command.Engine[argumentParser] {
	root := commandTree()
	return command.Engine[argumentParser]{Root: root, NewState: func(path []string) argumentParser {
		return argumentParser{arguments: argumentsForPath(path), watch: "0s"}
	}, DefaultRegister: registerOrdinaryParserFlags, Validate: func(p *argumentParser, fs *flag.FlagSet) error { return p.validate(fs) }, Prepare: func(p *argumentParser, args []string) ([]string, error) {
		return workspace.ExtractExecArguments(&p.arguments.Values, args)
	}}
}

// ParseArguments grants no external authority and performs no I/O.
func ParseArguments(args []string) (Arguments, error) {
	parsed, err := commandEngine().Parse(args)
	if err != nil {
		return Arguments{}, err
	}
	a := parsed.State.arguments
	if parsed.Help {
		a.Command = "help"
		a.HelpPath = parsed.HelpPath
	}
	return a, nil
}

// HelpText renders actual registered flags without external discovery.
func HelpText(path []string) (string, error) { return commandEngine().Help(path) }

// CommandUsage chooses scoped error guidance without executing a command.
func CommandUsage(argv []string) string { return commandEngine().UsageForArgs(argv) }

// CommandDefaults returns typed registration defaults without validating
// required user inputs or duplicating flag defaults in the TUI.
func CommandDefaults(path []string) (Arguments, error) {
	p, err := commandEngine().Defaults(path)
	if err != nil {
		return Arguments{}, err
	}
	if p.arguments.Command != "wait" {
		duration, parseErr := time.ParseDuration(p.watch)
		if parseErr != nil {
			return Arguments{}, parseErr
		}
		p.arguments.Watch = duration
	}
	return p.arguments, nil
}
