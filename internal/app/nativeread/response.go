package nativeread

import (
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	schedulehealth "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/health"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
)

// Response is a closed typed result union. Native's owning packages
// supply each value; the connector never reads private records or interprets an
// arbitrary JSON payload as a supported capability.
type Response struct {
	Version           int                                            `json:"version"`
	Operation         taskread.CatalogOperation                      `json:"operation"`
	ObservedAt        string                                         `json:"observed_at"`
	RootToken         string                                         `json:"root_token"`
	Context           *connectorfacts.ConnectorContextObservation    `json:"context,omitempty"`
	Workspaces        *[]workspacedescription.Description            `json:"workspaces,omitempty"`
	Workspace         *workspacedescription.Description              `json:"workspace,omitempty"`
	WorkspaceCursor   string                                         `json:"workspace_cursor,omitempty"`
	Checkpoints       *[]checkpointdescription.CheckpointDescription `json:"checkpoints,omitempty"`
	Checkpoint        *checkpointdescription.CheckpointDescription   `json:"checkpoint,omitempty"`
	CheckpointCursor  string                                         `json:"checkpoint_cursor,omitempty"`
	Teams             *teamcommand.Response                          `json:"teams,omitempty"`
	Team              *teamcommand.Response                          `json:"team,omitempty"`
	TeamDefault       *teamcommand.Response                          `json:"team_default,omitempty"`
	TeamCursor        string                                         `json:"team_cursor,omitempty"`
	Schedules         *[]scheduleview.ListRow                        `json:"schedules,omitempty"`
	Schedule          *scheduleview.Response                         `json:"schedule,omitempty"`
	ScheduleCursor    string                                         `json:"schedule_cursor,omitempty"`
	ScheduleHealth    *schedulehealth.Health                         `json:"schedule_health,omitempty"`
	SchedulePolicy    *schedulequota.QuotaPolicy                     `json:"schedule_policy,omitempty"`
	ScheduleHistory   *scheduleview.HistoryResponse                  `json:"schedule_history,omitempty"`
	ScheduleExecution *scheduleview.ExecutionResponse                `json:"schedule_execution,omitempty"`
}
