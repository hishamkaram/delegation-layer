// Package app composes public commands with durable task and supervisor APIs.
package app

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	schedulercontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// Arguments contains requested values only. Parsing grants no external authority.
type Arguments struct {
	TaskRead          TaskReadArguments
	NativeRead        NativeReadArguments
	NativeAccess      NativeAccessArguments
	Filesystem        FilesystemArguments
	Models            ScopedModelArguments
	SettlementKind    string
	SettlementPrepare bool
	SettlementConfirm string
	TasksAction       string
	PruneOlderThan    string
	PruneApply        bool
	pruneAge          time.Duration
	// pruneRequireBootstrap makes an apply that cannot hold the root
	// bootstrap lease stop instead of using the lock-free fallback. Only
	// automatic retention sets it.
	pruneRequireBootstrap        bool
	Gateway                      gatewaycommand.Arguments
	Connector                    ConnectorArguments
	LogStream                    string
	LogCursor                    string
	LogOffset                    int64
	LogLimit                     int64
	LogOffsetSet                 bool
	logOptionsSet                bool
	RemoteScope                  string
	RemoteApply                  bool
	RemoteDryRun                 bool
	remoteScopeSet               bool
	ResourceGuards               resourceadmission.GuardPolicy
	Device                       string
	RemoteRoot                   string
	RemoteCwd                    string
	InputManifest                string
	OutputManifest               string
	OutputDirectory              string
	RemoteExecutable             string
	SSHConfig                    string
	RemoteAfter                  string
	RemoteAction                 string
	Fingerprint                  string
	Stdio                        bool
	remoteBinding                *task.RemoteBinding
	remoteCancelID               string
	MessageID                    string
	RequestID                    string
	Answers                      string
	AnswersBytes                 []byte
	SuccessorTaskID              string
	HelpPath                     []string
	After                        uint64
	Command                      string
	SupervisorAction             string
	SupervisorFromStartup        string
	SupervisorRuntimeRestart     bool
	SupervisorUpgradePredecessor string
	SupervisorPrepareUpgrade     bool
	SupervisorCompleteUpgrade    string
	SupervisorRefreshOwner       bool
	SchedulerAction              string
	// SchedulerRetentionOlderThan opts scheduler serve into automatic task
	// history retention; empty leaves it off.
	SchedulerRetentionOlderThan string
	schedulerRetentionAge       time.Duration
	Root                        string
	PueueConfig                 string
	Runner                      string
	TaskID                      string
	Auto                        bool
	Provider                    string
	Brief                       string
	BriefBytes                  []byte
	Cwd                         string
	Config                      task.TaskConfig
	ReviewTarget                string
	ResumeTask                  string
	JSON                        bool
	Watch                       time.Duration
	WaitTaskIDs                 []string
	WaitAll                     bool
	Isolation                   string
	WorkspaceID                 string
	Base                        string
	WorkspaceBudget             string
	WorkspaceAction             string
	WorkspaceOperationID        string
	WorkspaceAfter              string
	WorkspaceLimit              int
	Discard                     bool
	ExecArguments               []string
	workspaceBinding            *task.WorkspaceBinding

	// Checkpoint values are requested only; creation targets reuse Cwd and
	// WorkspaceID, and status reuses Watch.
	CheckpointAction      string
	CheckpointID          string
	CheckpointOperationID string
	CheckpointAfter       string
	CheckpointLimit       int
	CheckpointBudget      string

	// Schedule values record the requested definition and query cursors only.
	ScheduleAction          string
	ScheduleID              string
	ScheduleCron            string
	ScheduleTimezone        string
	ScheduleTimezoneSet     bool
	ScheduleAfter           string
	ScheduleBefore          string
	ScheduleLimit           int
	ScheduleHook            *schedulercontract.FailureHook
	SchedulePolicyOperation string
	ScheduleQuotaHold       string
	ScheduleQuotaMaxHold    string

	TeamAction            string
	TeamDefaultAction     string
	TeamScope             string
	TeamID                string
	MemberID              string
	TeamDefinitionBytes   []byte
	TeamDefinition        string
	ExpectedTeamSelection *teamcontract.Selection
	TeamExpectedRevision  int64
	TeamAfter             string
	TeamLimit             int
	ProjectRoot           string
	teamTarget            *task.TeamTarget
	teamContext           *task.TeamContext

	// savedSupervisor is populated only by the continuation command after the
	// predecessor binding has been loaded and validated. It never comes from
	// public argv; continuation admission must reuse that exact authority.
	savedSupervisor *task.SupervisorRef
	// runnerOwnership is set only when continuation reuses recorded ownership.
	// A public --runner value remains custom even when it matches a managed path.
	runnerOwnership string
	// generatedTaskID is allocated by continue after its successor has passed
	// compatibility validation. It is never populated from public argv.
	generatedTaskID string
	// These flags are tracked separately from their values so an explicitly
	// empty unsupported supervisor option is rejected too.
	supervisorPueueConfigSet        bool
	supervisorRunnerSet             bool
	supervisorCompleteUpgradeSet    bool
	supervisorUpgradePredecessorSet bool
	supervisorRuntimeRestartSet     bool
	schedulerHostReadFD             int
	schedulerHostWriteFD            int
	schedulerResident               bool
}

func noteControlFlags(fs *flag.FlagSet, a *Arguments) {
	fs.Visit(func(selected *flag.Flag) {
		switch a.Command {
		case "logs":
			if selected.Name == "offset" {
				a.LogOffsetSet = true
			}
			if selected.Name == "offset" || selected.Name == "stream" || selected.Name == "limit" || selected.Name == "cursor" {
				a.logOptionsSet = true
			}
		case "supervisor":
			a.noteSupervisorControlFlag(selected.Name)
		case "scheduler":
			if selected.Name == "scheduler-host-read-fd" || selected.Name == "scheduler-host-write-fd" {
				a.schedulerResident = true
			}
		}
	})
}

func (a *Arguments) noteSupervisorControlFlag(name string) {
	switch name {
	case "pueue-config":
		a.supervisorPueueConfigSet = true
	case "runner":
		a.supervisorRunnerSet = true
	case "runtime-restart":
		a.supervisorRuntimeRestartSet = true
	case "upgrade-predecessor":
		a.supervisorUpgradePredecessorSet = true
	case "complete-upgrade":
		a.supervisorCompleteUpgradeSet = true
	}
}

func registerCommandFlags(fs *flag.FlagSet, a *Arguments, watch *string) {
	if a.Command == "help" || a.Command == "version" {
		return
	}
	fs.BoolVar(&a.JSON, "json", false, "emit versioned JSON")
	if a.Command == "filesystem" {
		registerFilesystemFlags(fs, a)
		return
	}
	if a.Command == "settle" {
		fs.StringVar(&a.SettlementKind, "kind", "task", "local maintenance target: task or inspection")
		fs.BoolVar(&a.SettlementPrepare, "prepare", false, "prepare an exact maintenance-only challenge without changing task state")
		fs.StringVar(&a.SettlementConfirm, "confirm", "", "explicit human approval of the exact reviewed challenge")
		return
	}
	if a.Command == "tasks" {
		registerTasksFlags(fs, a)
		return
	}
	if registerConnectorCommandFlags(fs, a) {
		return
	}
	if registerResidentCommandFlags(fs, a) {
		return
	}
	if a.Command == "collect" || a.Command == "events" {
		fs.StringVar(watch, "watch", "0s", "finite observation bound")
	}
	if registerInteractionFlags(fs, a) {
		return
	}
	if a.Command == "models" {
		registerScopedModelFlags(fs, a)
		fs.StringVar(&a.Provider, "provider", "", "provider profile")
		fs.StringVar(&a.Cwd, "cwd", "", "working directory (default: current directory)")
		return
	}
	if a.Command == "capabilities" {
		fs.StringVar(&a.Provider, "provider", "", "provider profile")
		return
	}
	if a.Command == "preflight" {
		fs.StringVar(&a.Provider, "provider", "", "provider profile")
		fs.StringVar(&a.Cwd, "cwd", "", "absolute working directory")
		fs.StringVar(&a.Config.Permission, "permission", config.DefaultMode, "permission intent")
		fs.StringVar(&a.Config.Budget, "budget", "", "required execution budget: positive duration or unlimited")
		fs.StringVar(&a.Config.NativeTimeout, "native-timeout", "", "optional provider-native timeout")
		fs.StringVar(&a.Config.Model, "model", "", "requested model")
		fs.StringVar(&a.Config.Effort, "effort", "", "requested effort")
		fs.StringVar(&a.ReviewTarget, "review-target", "", "Codex review target: uncommitted, base:BRANCH, or commit:SHA")
		return
	}
	registerAdmissionFlags(fs, a)
}

func registerResidentCommandFlags(fs *flag.FlagSet, a *Arguments) bool {
	switch a.Command {
	case "supervisor":
		switch a.SupervisorAction {
		case "restart":
			fs.StringVar(&a.SupervisorFromStartup, "from-startup", "", "exact original startup token from status --runtime-restart")
		case "status":
			fs.StringVar(&a.SupervisorUpgradePredecessor, "upgrade-predecessor", "", "observe the exact upgrade predecessor without advancing its operation")
			fs.BoolVar(&a.SupervisorRuntimeRestart, "runtime-restart", false, "observe dated daemon Wait custody for an explicit restart")
		case "ensure-owner":
			fs.BoolVar(&a.SupervisorPrepareUpgrade, "prepare-upgrade", false, "drain this root before installing an upgrade")
			fs.StringVar(&a.SupervisorCompleteUpgrade, "complete-upgrade", "", "complete this exact prepared upgrade operation")
			fs.BoolVar(&a.SupervisorRefreshOwner, "refresh-owner", false, "explicitly refresh the authenticated installed helper before v5 contact")
		}
		return true
	case "scheduler":
		switch a.SchedulerAction {
		case "run":
			fs.IntVar(&a.schedulerHostReadFD, "scheduler-host-read-fd", 0, "private host channel")
			fs.IntVar(&a.schedulerHostWriteFD, "scheduler-host-write-fd", 0, "private resident channel")
		case "serve":
			fs.StringVar(&a.SchedulerRetentionOlderThan, "retention-older-than", "", "opt in: retire task history older than AGE (e.g. 30d) every 24h while serving")
		}
		return true
	default:
		return false
	}
}

func (a *Arguments) validate(positional []string, watch string) error {
	if err := a.validatePaths(); err != nil {
		return err
	}
	return a.validateCommand(positional, watch)
}

func (a *Arguments) validatePaths() error {
	for _, p := range []string{a.Root, a.PueueConfig, a.Runner} {
		if p != "" && !filepath.IsAbs(p) {
			return errors.New("root, pueue-config and runner must be absolute paths")
		}
	}
	return nil
}

func (a *Arguments) validateCommand(positional []string, watch string) error {
	switch a.Command {
	case "filesystem":
		return validateFilesystemArguments(*a, positional)
	case "context", "resolve", "result", "origin":
		return validateConnectorArguments(a, positional)
	case "help", "version", "providers", "tui":
		return validateNoPositional(a.Command, positional)
	case "supervisor":
		return a.validateSupervisor(positional)
	case "scheduler":
		return a.validateSchedulerCommand(positional)
	case "models":
		return a.validateModels(positional)
	case "capabilities":
		return validateCapabilities(positional, a.Provider)
	case "preflight", "continue", "dispatch":
		return a.validatePreparationCommand(positional)
	case "status", "collect", "cancel", "logs", "reply", "steer", "events":
		return a.validateTaskInteraction(positional, watch)
	case "recheck", "settle":
		return validateTaskReviewArguments(a, positional)
	case "tasks":
		return a.validateTasks(positional)
	}
	return nil
}

func (a *Arguments) validateSchedulerCommand(positional []string) error {
	if a.schedulerResident && (a.SchedulerAction != "run" || a.schedulerHostReadFD != 3 || a.schedulerHostWriteFD != 4) {
		return errors.New("scheduler resident requires its exact inherited host channels")
	}
	if a.SchedulerRetentionOlderThan != "" {
		age, err := retention.ParseAge(a.SchedulerRetentionOlderThan)
		if err != nil {
			return fmt.Errorf("--retention-older-than: %w", err)
		}
		a.schedulerRetentionAge = age
	}
	switch a.SchedulerAction {
	case "serve", "status", "stop", "run", "migrate":
		return validateNoPositional("scheduler "+a.SchedulerAction, positional)
	default:
		return errors.New("scheduler requires serve, status, stop, run or migrate")
	}
}

func (a *Arguments) validateSupervisor(positional []string) error {
	if a.SupervisorAction != "status" && a.SupervisorAction != "migrate" && a.SupervisorAction != "stop-owner" && a.SupervisorAction != "ensure-owner" && a.SupervisorAction != "restart" {
		return errors.New("supervisor requires status, migrate, restart, ensure-owner or stop-owner")
	}
	if a.supervisorPueueConfigSet || a.supervisorRunnerSet {
		return errors.New("supervisor does not accept --pueue-config or --runner")
	}
	if err := a.validateSupervisorSelection(); err != nil {
		return err
	}

	if a.SupervisorPrepareUpgrade && a.SupervisorCompleteUpgrade != "" {
		return errors.New("--prepare-upgrade and --complete-upgrade are mutually exclusive")
	}
	if a.supervisorCompleteUpgradeSet || a.SupervisorCompleteUpgrade != "" {
		if _, err := infrastructure.ParseUpgradeOperationID(a.SupervisorCompleteUpgrade); err != nil {
			return errors.New("--complete-upgrade requires a canonical upgrade operation ID")
		}
	}
	return validateNoPositional("supervisor", positional)
}

func (a *Arguments) validateSupervisorSelection() error {
	if a.supervisorUpgradePredecessorSet || a.SupervisorUpgradePredecessor != "" {
		if a.SupervisorAction != "status" || a.SupervisorRuntimeRestart || a.supervisorRuntimeRestartSet {
			return errors.New("--upgrade-predecessor requires supervisor status without --runtime-restart")
		}
		if _, err := infrastructure.ParseUpgradeOperationID(a.SupervisorUpgradePredecessor); err != nil {
			return errors.New("--upgrade-predecessor requires a canonical upgrade operation ID")
		}
	}
	if a.SupervisorAction == "restart" {
		if _, err := infrastructure.ParseRuntimeRestartReference(a.SupervisorFromStartup); err != nil {
			return errors.New("supervisor restart requires a canonical --from-startup token from status --runtime-restart")
		}
	}
	return nil
}

func (a *Arguments) validateModels(positional []string) error {
	if a.Cwd != "" && !filepath.IsAbs(a.Cwd) {
		return errors.New("models --cwd must be absolute")
	}
	if err := validateScopedModelArguments(*a); err != nil {
		return err
	}
	return validateCapabilities(positional, a.Provider)
}

func (a *Arguments) validatePreparationCommand(positional []string) error {
	if _, err := task.ParseOutputSilenceTimeout(a.Config.OutputSilenceTimeout); err != nil {
		return err
	}
	switch a.Command {
	case "preflight":
		return a.validatePreflight(positional)
	case "continue":
		return a.validateContinue(positional)
	case "dispatch":
		return a.validateDispatch(positional)
	default:
		return nil
	}
}

func (a *Arguments) validateTaskInteraction(positional []string, watch string) error {
	if err := a.validateInteractionConnectorGuards(); err != nil {
		return err
	}
	if err := a.validateTaskCommand(positional, watch); err != nil {
		return err
	}
	if a.Connector.ExpectedRoot != "" && strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("connector guards require a local task ID")
	}
	if a.Connector.IncludeExecutionAssurance && strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("execution assurance diagnostic requires a local task ID")
	}
	if a.Connector.ObserveOnly && a.Connector.ExpectedRoot == "" {
		return errors.New("observe-only status requires the complete immutable connector guards; use task-read status for a local task")
	}
	if err := a.validateInteractionArguments(); err != nil {
		return err
	}
	return a.validateLogArguments()
}

func (a *Arguments) validateInteractionConnectorGuards() error {
	if a.Command == "cancel" || a.Command == "status" || a.Command == "collect" || hasConnectorGuards(a.Connector) {
		if a.remoteCancelID != "" {
			if err := task.ValidateTaskID(a.remoteCancelID); err != nil {
				return err
			}
		}
		if err := validateConnectorArguments(a, nil); err != nil {
			return err
		}
	}
	return nil
}

func (a *Arguments) validateRecheck(positional []string) error {
	if len(positional) != 1 {
		return errors.New("exactly one task ID is required")
	}
	a.TaskID = positional[0]
	if strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("recheck is unsupported for remote references")
	}
	return task.ValidateTaskID(a.TaskID)
}

func validateNoPositional(command string, positional []string) error {
	if len(positional) != 0 {
		return fmt.Errorf("unexpected extra argument %q for %s", positional[0], command)
	}
	return nil
}

func validateCapabilities(positional []string, provider string) error {
	if err := validateNoPositional("capabilities", positional); err != nil {
		return err
	}
	return config.ValidateProvider(provider)
}

func (a *Arguments) validatePreflight(positional []string) error {
	if err := validateNoPositional("preflight", positional); err != nil {
		return err
	}
	if err := config.ValidateProvider(a.Provider); err != nil {
		return err
	}
	if !filepath.IsAbs(a.Cwd) {
		return errors.New("preflight requires --cwd ABS")
	}
	if err := config.ValidateMode(a.Config.Permission); err != nil {
		return err
	}
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return err
	}
	return a.applyReviewTarget()
}

func (a *Arguments) validateContinue(positional []string) error {
	if err := validateNoPositional("continue", positional); err != nil {
		return err
	}
	if a.TaskID == "" {
		return errors.New("continue requires --task TASK_ID")
	}
	if strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("continue is unsupported for remote references")
	}
	if err := task.ValidateTaskID(a.TaskID); err != nil {
		return err
	}
	if err := validateContentSources(a.Brief, a.BriefBytes, false); err != nil {
		return err
	}
	if a.Brief != "" && !filepath.IsAbs(a.Brief) {
		return errors.New("continue --brief must be an absolute path")
	}
	if err := a.validateContinuationIdentity(); err != nil {
		return err
	}
	_, err := config.ParseExecutionBudget(a.Config.Budget)
	return err
}

func (a *Arguments) validateContinuationIdentity() error {
	if a.SuccessorTaskID != "" {
		if err := task.ValidateTaskID(a.SuccessorTaskID); err != nil {
			return err
		}
		if a.SuccessorTaskID == a.TaskID {
			return errors.New("successor must differ from predecessor")
		}
	}
	if hasConnectorGuards(a.Connector) {
		if err := validateConnectorArguments(a, nil); err != nil {
			return err
		}
		if a.SuccessorTaskID == "" || a.Connector.SuccessorOriginFile == "" || a.Connector.ExpectedSpecSHA256 == "" {
			return errors.New("guarded continue requires successor id, fresh origin and expected predecessor spec")
		}
		if a.Connector.SuccessorOriginFile == "-" && a.Connector.OriginFile == "-" {
			return errors.New("predecessor and successor origins cannot both consume stdin")
		}
	}
	return nil
}

func (a *Arguments) validateTaskCommand(positional []string, watch string) error {
	if len(positional) != 1 {
		return errors.New("exactly one task ID is required")
	}
	a.TaskID = positional[0]
	if err := validateRoutedTaskID(a.TaskID); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(watch)
	if err != nil || parsed < 0 {
		return errors.New("watch must be a finite nonnegative duration")
	}
	a.Watch = parsed
	return nil
}

func (a *Arguments) validateDispatch(positional []string) error {
	if err := validateGuardedDispatchArguments(a); err != nil {
		return err
	}
	if a.Device != "" {
		return a.validateRemoteDispatch(positional)
	}
	if err := validateWorkspaceDispatch(*a); err != nil {
		return err
	}
	if len(positional) != 0 {
		return errors.New("dispatch does not accept positional arguments or raw argv")
	}
	if err := a.validateDispatchProvider(); err != nil {
		return err
	}
	if err := validateContentSources(a.Brief, a.BriefBytes, true); err != nil {
		return err
	}
	if a.WorkspaceID == "" && !filepath.IsAbs(a.Cwd) {
		return errors.New("dispatch requires --brief FILE and --cwd ABS or --workspace ID")
	}
	if err := config.ValidateMode(a.Config.Permission); err != nil {
		return err
	}
	if _, err := config.ParseExecutionBudget(a.Config.Budget); err != nil {
		return err
	}
	if err := a.applyReviewTarget(); err != nil {
		return err
	}
	return a.validateDispatchIDs()
}

func (a *Arguments) applyReviewTarget() error {
	if a.ReviewTarget == "" {
		return nil
	}
	target, err := parseReviewTarget(a.ReviewTarget)
	if err != nil {
		return err
	}
	a.Config.ReviewTarget = &target
	return nil
}

func parseReviewTarget(value string) (task.ReviewTarget, error) {
	if value == task.ReviewTargetUncommitted {
		return task.ReviewTarget{Kind: task.ReviewTargetUncommitted}, nil
	}
	for _, kind := range []string{task.ReviewTargetBase, task.ReviewTargetCommit} {
		prefix := kind + ":"
		if strings.HasPrefix(value, prefix) {
			target := task.ReviewTarget{Kind: kind, Value: strings.TrimPrefix(value, prefix)}
			if err := task.ValidateReviewTarget(&target); err != nil {
				return task.ReviewTarget{}, err
			}
			return target, nil
		}
	}
	return task.ReviewTarget{}, errors.New("review target must be uncommitted, base:BRANCH, or commit:SHA")
}

func (a *Arguments) validateDispatchProvider() error {
	if err := validateTeamTargetInputs(*a); err != nil {
		return err
	}
	if a.Auto {
		if a.Provider != "" {
			return errors.New("--auto and --provider cannot be used together")
		}
		return nil
	}
	if a.Provider == "" && requestedTeamTarget(*a) != nil {
		return nil
	}
	return config.ValidateProvider(a.Provider)
}

func (a *Arguments) validateDispatchIDs() error {
	for _, id := range []string{a.TaskID, a.ResumeTask} {
		if id != "" {
			if err := task.ValidateTaskID(id); err != nil {
				return err
			}
		}
	}
	if a.TaskID != "" && a.TaskID == a.ResumeTask {
		return errors.New("continuation requires a different task ID")
	}
	if a.Auto && a.ResumeTask != "" {
		return errors.New("automatic dispatch cannot resume a predecessor")
	}
	return nil
}

func (a *Arguments) validateInteractionArguments() error {
	if a.Command != "reply" && a.Command != "steer" {
		return nil
	}
	if err := task.ValidateTaskID(a.MessageID); err != nil {
		return err
	}
	if a.Command == "reply" {
		if err := validateContentSources(a.Answers, a.AnswersBytes, true); err != nil {
			return err
		}
	}
	if a.Command == "reply" && a.RequestID == "" {
		return errors.New("reply requires --request ID --answers FILE --id MESSAGE_ID")
	}
	if a.Command == "steer" {
		return validateContentSources(a.Brief, a.BriefBytes, true)
	}
	return nil
}

func registerInteractionFlags(fs *flag.FlagSet, a *Arguments) bool {
	if a.Command == "reply" || a.Command == "steer" {
		fs.StringVar(&a.MessageID, "id", "", "idempotent message ID")
		if a.Command == "reply" {
			fs.StringVar(&a.RequestID, "request", "", "pending request ID")
			fs.StringVar(&a.Answers, "answers", "", "answers JSON file")
		} else {
			fs.StringVar(&a.Brief, "brief", "", "steering brief file")
		}
		return true
	}
	if a.Command == "events" {
		fs.Uint64Var(&a.After, "after", 0, "last observed event sequence")
		return true
	}
	if a.Command == "dispatch" || a.Command == "continue" || a.Command == "preflight" {
		fs.BoolVar(&a.Config.Interactive, "interactive", false, "enable native clarification and supported steering")
	}

	return false
}

// guardFlag exposes positive default-on CLI flags while keeping zero-value
// Arguments safe for programmatic callers.
type guardFlag struct{ disabled *bool }

func (f guardFlag) String() string {
	if f.disabled == nil {
		return "true"
	}
	return strconv.FormatBool(!*f.disabled)
}
func (f guardFlag) IsBoolFlag() bool { return true }
func (f guardFlag) Set(value string) error {
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	*f.disabled = !enabled
	return nil
}

// registerAdmissionFlags owns flags for fresh ordinary admission only.
func registerAdmissionFlags(fs *flag.FlagSet, a *Arguments) {
	if a.Command != "dispatch" && a.Command != "continue" {
		return
	}
	fs.StringVar(&a.Config.OutputSilenceTimeout, "output-silence-timeout", "", "optional provider output-silence limit; 0 disables")
	fs.Var(guardFlag{disabled: &a.ResourceGuards.DisableCPU}, "cpu-guard", "check CPU pressure before fresh admission (default true)")
	fs.Var(guardFlag{disabled: &a.ResourceGuards.DisableMemory}, "memory-guard", "check memory pressure before fresh admission (default true)")
	if a.Command == "continue" {
		fs.StringVar(&a.TaskID, "task", "", "predecessor task ID")
		fs.StringVar(&a.SuccessorTaskID, "id", "", "stable successor task ID")
		fs.StringVar(&a.Brief, "brief", "", "optional follow-up brief file")
		fs.StringVar(&a.Config.Budget, "budget", "", "required continuation budget: positive duration or unlimited")
		fs.StringVar(&a.Config.Model, "model", "", "continuation model override")
		fs.StringVar(&a.Config.Effort, "effort", "", "continuation effort override")
		return
	}
	fs.StringVar(&a.TaskID, "id", "", "task ID")
	fs.BoolVar(&a.Auto, "auto", false, "select the first ready provider")
	fs.StringVar(&a.Provider, "provider", "", "provider profile")
	fs.StringVar(&a.Brief, "brief", "", "brief file")
	fs.StringVar(&a.Cwd, "cwd", "", "absolute working directory")
	fs.StringVar(&a.Config.Permission, "permission", config.DefaultMode, "permission intent")
	fs.StringVar(&a.Config.Budget, "budget", "", "required execution budget: positive duration or unlimited")
	fs.StringVar(&a.Config.NativeTimeout, "native-timeout", "", "optional agy timeout within the task budget")
	fs.StringVar(&a.Config.Model, "model", "", "requested model")
	fs.StringVar(&a.Config.Effort, "effort", "", "requested effort")
	fs.StringVar(&a.ReviewTarget, "review-target", "", "Codex review target: uncommitted, base:BRANCH, or commit:SHA")
	fs.StringVar(&a.ResumeTask, "resume-task", "", "exact predecessor task ID")
	fs.StringVar(&a.Isolation, "isolation", "", "optional workspace isolation: git-worktree")
	fs.StringVar(&a.WorkspaceID, "workspace", "", "retained managed workspace ID")
	fs.StringVar(&a.Base, "base", "", "committed Git base (default: HEAD)")
	fs.StringVar(&a.WorkspaceBudget, "workspace-budget", "", "finite workspace helper budget (default: 5m)")
	registerTeamTargetFlags(fs, a)
}

// validateContentSources preserves absent versus explicitly supplied content.
// The content owner validates the bytes; argv can only select the file path.
func validateContentSources(path string, content []byte, required bool) error {
	if path != "" && content != nil {
		return errors.New("choose a file path or inline content, not both")
	}
	if required && path == "" && content == nil {
		return errors.New("a content file or inline content is required")
	}
	return nil
}
