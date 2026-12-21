package taskread

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const DefaultCatalogPageSize = 50

// NormalizeCatalogRequest validates the closed operation's field subset and
// decodes byte-safe paths once, before the owning public API sees input.
func NormalizeCatalogRequest(op CatalogOperation, request CatalogRequest) (CatalogRequest, error) {
	if request.Version != 1 || request.Limit < 0 || request.Limit > DefaultCatalogPageSize || len(request.Cursor) > 4096 {
		return request, errors.New("native read version or request bounds invalid")
	}
	remaining, err := catalogRequestRemainder(op, request)
	if err != nil {
		return request, err
	}
	if remaining != (CatalogRequest{}) {
		return request, errors.New("request contains fields unrelated to the selected Native read")
	}
	if err = validateCatalogIdentity(op, request); err != nil {
		return request, err
	}
	request.Cwd, err = pathwire.DecodePathJSON(request.Cwd, request.CwdBase64)
	if err != nil {
		return request, err
	}
	request.CwdBase64 = ""
	request.ProjectRoot, err = pathwire.DecodePathJSON(request.ProjectRoot, request.ProjectRootBase64)
	if err != nil {
		return request, err
	}
	request.ProjectRootBase64 = ""
	for _, path := range []string{request.Cwd, request.ProjectRoot} {
		if path != "" && !filepath.IsAbs(path) {
			return request, errors.New("native read paths must be absolute")
		}
	}
	if request.Limit == 0 {
		request.Limit = DefaultCatalogPageSize
	}
	return request, nil
}

func validateCatalogIdentity(op CatalogOperation, request CatalogRequest) error {
	for _, id := range []string{request.ID, request.OperationID} {
		if id != "" {
			if err := recordid.ValidateTaskID(id); err != nil {
				return err
			}
		}
	}
	switch op {
	case Workspace, Checkpoint, Schedule, ScheduleHealth, SchedulePolicy, ScheduleHistory, ScheduleExecution:
		if request.ID == "" {
			return errors.New("native read requires id")
		}
	case Context, Workspaces, Checkpoints, Teams, Team, TeamDefault, Schedules:
	}
	return nil
}

func catalogRequestRemainder(op CatalogOperation, request CatalogRequest) (CatalogRequest, error) {
	remaining := request
	remaining.Version = 0
	switch op {
	case Context:
		remaining.Cwd, remaining.CwdBase64 = "", ""
	case Workspaces, Checkpoints, Schedules:
		remaining.Cursor, remaining.Limit = "", 0
	case Workspace:
		remaining.ID, remaining.OperationID = "", ""
	case Checkpoint, Schedule, ScheduleHealth, SchedulePolicy, ScheduleExecution:
		remaining.ID = ""
	case Teams:
		remaining.Cursor, remaining.Limit, remaining.Cwd, remaining.CwdBase64, remaining.ProjectRoot, remaining.ProjectRootBase64 = "", 0, "", "", "", ""
	case Team:
		remaining.Scope, remaining.TeamID, remaining.Cwd, remaining.CwdBase64, remaining.ProjectRoot, remaining.ProjectRootBase64 = "", "", "", "", "", ""
	case TeamDefault:
		remaining.Cwd, remaining.CwdBase64, remaining.ProjectRoot, remaining.ProjectRootBase64 = "", "", "", ""
	case ScheduleHistory:
		remaining.ID, remaining.Cursor, remaining.Limit = "", "", 0
	default:
		return remaining, errors.New("unsupported native catalog read operation")
	}
	return remaining, nil
}
