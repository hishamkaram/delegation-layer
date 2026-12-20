// Package taskread exposes typed Native reads without acquiring task mutation
// authority. Taskdir and lifecycle records remain the only source of truth.
package taskread

import (
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
)

type Operation string

const (
	List   Operation = "list"
	Show   Operation = "show"
	Status Operation = "status"
	Events Operation = "events"
	Logs   Operation = "logs"
	Result Operation = "result"
)

// Request is invocation-local selection data, not a persisted permission grant.
type Request struct {
	Operation    Operation
	TaskID       string
	ExpectedRoot string
	Cursor       string
	Limit        int
	Search       string
	Admission    string
	Liveness     string
	Publication  string
	Status       string
	After        uint64
	Stream       string
	Offset       int64
	OffsetSet    bool
	Descriptor   *taskpayload.PayloadDescriptor
}

type TaskDetails struct {
	Request         *taskspec.TaskRecord            `json:"request"`
	EffectiveConfig effectivepolicy.EffectiveConfig `json:"effective_config"`
	Containment     string                          `json:"containment"`
	Approval        string                          `json:"approval"`
	CreatedAt       string                          `json:"created_at"`
	SpecSHA256      string                          `json:"spec_sha256"`
	MetaSHA256      string                          `json:"meta_sha256"`
}

type HistoryEntry struct {
	TaskID      string `json:"task_id"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	Cwd         string `json:"cwd,omitempty"`
	CwdBase64   string `json:"cwd_base64,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	Admission   string `json:"admission,omitempty"`
	Liveness    string `json:"liveness,omitempty"`
	Publication string `json:"publication,omitempty"`
	Status      string `json:"status,omitempty"`
	FailureCode string `json:"failure_code,omitempty"`
	ObservedAt  string `json:"observed_at,omitempty"`
	Fault       string `json:"fault,omitempty"`
}

type HistoryProgress struct {
	Indexed    int64  `json:"indexed"`
	Observed   int64  `json:"observed"`
	Faults     int64  `json:"faults"`
	Unobserved int64  `json:"unobserved"`
	LastScan   string `json:"last_scan,omitempty"`
	Incomplete bool   `json:"incomplete"`
}

type HistoryPage struct {
	Entries    []HistoryEntry  `json:"entries"`
	NextCursor string          `json:"next_cursor,omitempty"`
	Progress   HistoryProgress `json:"progress"`
	EOF        bool            `json:"eof"`
	Complete   bool            `json:"complete"`
}

// LogRange describes exactly the released bytes. WholeSHA256 is expected sealed
// metadata, not a claim that the full raw stream was rehashed by this read.
type LogRange struct {
	Stream            string `json:"stream"`
	Offset            int64  `json:"offset"`
	Length            int64  `json:"length"`
	ObservedSize      int64  `json:"observed_size"`
	Sealed            bool   `json:"sealed"`
	WholeSHA256       string `json:"whole_sha256,omitempty"`
	RangeSHA256       string `json:"range_sha256,omitempty"`
	Cursor            string `json:"cursor"`
	Data              []byte `json:"data_base64"`
	EndOfObservedFile bool   `json:"end_of_observed_file"`
}

type Response struct {
	Version     int                                 `json:"version"`
	Operation   Operation                           `json:"operation"`
	RootToken   string                              `json:"root_token"`
	TaskID      string                              `json:"task_id,omitempty"`
	Task        *TaskDetails                        `json:"task,omitempty"`
	History     *HistoryPage                        `json:"history,omitempty"`
	Interaction *taskinteraction.InteractionState   `json:"interaction,omitempty"`
	Events      *[]taskinteraction.InteractionEvent `json:"events,omitempty"`
	EventCursor *uint64                             `json:"event_cursor,omitempty"`
	Logs        *[]logdescriptor.LogDescriptor      `json:"logs,omitempty"`
	LogRange    *LogRange                           `json:"log_range,omitempty"`
	ResultRange *resultread.Range                   `json:"result_range,omitempty"`
}

type CatalogOperation string

const (
	Context           CatalogOperation = "context"
	Workspaces        CatalogOperation = "workspaces"
	Workspace         CatalogOperation = "workspace"
	Checkpoints       CatalogOperation = "checkpoints"
	Checkpoint        CatalogOperation = "checkpoint"
	Teams             CatalogOperation = "teams"
	Team              CatalogOperation = "team"
	TeamDefault       CatalogOperation = "team-default"
	Schedules         CatalogOperation = "schedules"
	Schedule          CatalogOperation = "schedule"
	ScheduleHealth    CatalogOperation = "schedule-health"
	SchedulePolicy    CatalogOperation = "schedule-policy"
	ScheduleHistory   CatalogOperation = "schedule-history"
	ScheduleExecution CatalogOperation = "schedule-execution"
)

// CatalogRequest is a closed read request. Each operation validates its exact
// field subset; it cannot encode command strings, mutation actions, or argv.
type CatalogRequest struct {
	Version           int    `json:"version"`
	ID                string `json:"id,omitempty"`
	Cursor            string `json:"cursor,omitempty"`
	Limit             int    `json:"limit,omitempty"`
	Cwd               string `json:"cwd,omitempty"`
	CwdBase64         string `json:"cwd_base64,omitempty"`
	ProjectRoot       string `json:"project_root,omitempty"`
	ProjectRootBase64 string `json:"project_root_base64,omitempty"`
	Scope             string `json:"scope,omitempty"`
	TeamID            string `json:"team_id,omitempty"`
	OperationID       string `json:"operation_id,omitempty"`
}
