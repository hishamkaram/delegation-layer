package app

import (
	schedulercontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	workspacescore "github.com/hishamkaram/delegation-layer/internal/workspaces"
)

// NativeReadResponse is a closed typed result union. Native's owning packages
// supply each value; the connector never reads private records or interprets an
// arbitrary JSON payload as a supported capability.
type NativeReadResponse struct {
	Version           int                                     `json:"version"`
	Operation         taskread.CatalogOperation               `json:"operation"`
	ObservedAt        string                                  `json:"observed_at"`
	RootToken         string                                  `json:"root_token"`
	Context           *taskdir.ConnectorContextObservation    `json:"context,omitempty"`
	Workspaces        *[]WorkspaceResponse                    `json:"workspaces,omitempty"`
	Workspace         *WorkspaceResponse                      `json:"workspace,omitempty"`
	WorkspaceCursor   string                                  `json:"workspace_cursor,omitempty"`
	Checkpoints       *[]workspacescore.CheckpointDescription `json:"checkpoints,omitempty"`
	Checkpoint        *workspacescore.CheckpointDescription   `json:"checkpoint,omitempty"`
	CheckpointCursor  string                                  `json:"checkpoint_cursor,omitempty"`
	Teams             *TeamsResponse                          `json:"teams,omitempty"`
	Team              *TeamsResponse                          `json:"team,omitempty"`
	TeamDefault       *TeamsResponse                          `json:"team_default,omitempty"`
	TeamCursor        string                                  `json:"team_cursor,omitempty"`
	Schedules         *[]ScheduleListRow                      `json:"schedules,omitempty"`
	Schedule          *ScheduleResponse                       `json:"schedule,omitempty"`
	ScheduleCursor    string                                  `json:"schedule_cursor,omitempty"`
	ScheduleHealth    *schedulercontract.Health               `json:"schedule_health,omitempty"`
	SchedulePolicy    *schedulercontract.QuotaPolicy          `json:"schedule_policy,omitempty"`
	ScheduleHistory   *ScheduleHistoryResponse                `json:"schedule_history,omitempty"`
	ScheduleExecution *ScheduleExecutionResponse              `json:"schedule_execution,omitempty"`
}
