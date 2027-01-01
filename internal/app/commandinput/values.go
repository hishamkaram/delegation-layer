// Package commandinput defines untrusted options shared by the CLI and typed callers.
package commandinput

import (
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput/native"
	gatewayinput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// Values groups requested command inputs. No stored execution authority is accepted here.
type Values struct {
	Upgrade         UpgradeOptions
	ResourceGuards  resourceadmission.GuardPolicy
	TaskRead        TaskReadArguments
	NativeRead      native.Read
	NativeAccess    native.Access
	Filesystem      FilesystemArguments
	Models          ScopedModelArguments
	Gateway         gatewayinput.Arguments
	Connector       ConnectorArguments
	SuccessorTaskID string
	HelpPath        []string
	After           uint64
	Command         string
	Root            string
	PueueConfig     string
	Runner          string
	TaskID          string
	Auto            bool
	Provider        string
	Brief           string
	BriefBytes      []byte
	Cwd             string
	Config          taskrequest.TaskConfig
	// InteractionOmitted means the caller gave no --interactive choice.
	InteractionOmitted bool
	ReviewTarget       string
	ResumeTask         string
	JSON               bool
	Watch              time.Duration

	SettlementOptions
	PruningOptions
	AlertOptions
	LogOptions
	RemoteOptions
	MessageOptions
	SupervisorOptions
	SchedulerOptions
	WaitOptions
	AttachOptions
	WorkspaceOptions
	CheckpointOptions
	ScheduleOptions
	TeamOptions
}

type SettlementOptions struct {
	SettlementKind    string
	SettlementPrepare bool
	SettlementConfirm string
}

type PruningOptions struct {
	TasksAction    string
	PruneOlderThan string
	PruneApply     bool
}

type AlertOptions struct {
	AlertsAction string
	// AlertDesktop is "on", "off", or empty to keep the saved choice.
	AlertDesktop string
	// AlertCommand is the person's program, or empty to keep the saved one.
	AlertCommand      string
	AlertTimeout      time.Duration
	AlertClearCommand bool
}

type LogOptions struct {
	LogStream    string
	LogCursor    string
	LogOffset    int64
	LogLimit     int64
	LogOffsetSet bool
}

type RemoteOptions struct {
	RemoteScope      string
	RemoteApply      bool
	RemoteDryRun     bool
	Device           string
	RemoteRoot       string
	RemoteCwd        string
	InputManifest    string
	OutputManifest   string
	OutputDirectory  string
	RemoteExecutable string
	SSHConfig        string
	RemoteAfter      string
	RemoteAction     string
	Fingerprint      string
	Stdio            bool
}

type MessageOptions struct {
	MessageID string
	RequestID string
	// QuestionSequence is the event that asked, or zero if the caller did not say.
	QuestionSequence uint64
	Answers          string
	AnswersBytes     []byte
	// Dismissal ends the question without an answer: an action of package
	// dismissal, or empty.
	Dismissal string
	// Author is the label the caller chose, or empty for the surface's name.
	Author string
}

type UpgradeOptions struct {
	Archive, SHA256, InstallDir, Channel, Source, Node string
	SetDefault, Tasks                                  string
	Ask, Continue, Status                              bool
	Login, DiscardOffer                                string
}

type SupervisorOptions struct {
	SupervisorAction             string
	SupervisorFromStartup        string
	SupervisorRuntimeRestart     bool
	SupervisorUpgradePredecessor string
	SupervisorPrepareUpgrade     bool
	SupervisorCompleteUpgrade    string
	SupervisorAbandonUpgrade     string
	SupervisorRefreshOwner       bool
}

type SchedulerOptions struct {
	SchedulerAction  string
	SchedulerHandoff string
	// An explicit age applies to this serve unless the caller requests saving it.
	SchedulerRetentionOlderThan string
	SchedulerSaveRetention      bool
	SchedulerDisableRetention   bool
}

type AttachOptions struct {
	AttachAll    bool
	AttachNative bool
	// AttachInput reads messages for the task from standard input.
	AttachInput bool
	// AttachAfter is the cursor of the last record the caller handled.
	AttachAfter string
}

type WaitOptions struct {
	WaitTaskIDs []string
	WaitAll     bool
}

type WorkspaceOptions struct {
	Isolation            string
	WorkspaceID          string
	Base                 string
	WorkspaceBudget      string
	WorkspaceAction      string
	WorkspaceOperationID string
	WorkspaceAfter       string
	WorkspaceLimit       int
	Discard              bool
	ExecArguments        []string
}

type CheckpointOptions struct {
	// Checkpoint values are requested only; creation targets reuse Cwd and
	// WorkspaceID, and status reuses Watch.
	CheckpointAction      string
	CheckpointID          string
	CheckpointOperationID string
	CheckpointAfter       string
	CheckpointLimit       int
	CheckpointBudget      string
}

type ScheduleOptions struct {
	// Schedule values record the requested definition and query cursors only.
	ScheduleAction          string
	ScheduleID              string
	ScheduleCron            string
	ScheduleTimezone        string
	ScheduleTimezoneSet     bool
	ScheduleAfter           string
	ScheduleBefore          string
	ScheduleLimit           int
	ScheduleHook            *schedulehookcontract.FailureHook
	SchedulePolicyOperation string
	ScheduleQuotaHold       string
	ScheduleQuotaMaxHold    string
}

type TeamOptions struct {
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
}

func (a Values) ValidatePaths() error {
	for _, p := range []string{a.Root, a.PueueConfig, a.Runner} {
		if p != "" && !filepath.IsAbs(p) {
			return errors.New("root, pueue-config and runner must be absolute paths")
		}
	}
	return nil
}

// OwnsTerminal reports that the command shows a screen to a person.
func (a Values) OwnsTerminal() bool {
	return a.Command == "tui" || a.Command == "attach" && !a.JSON
}
