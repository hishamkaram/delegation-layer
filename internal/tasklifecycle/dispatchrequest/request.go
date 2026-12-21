package dispatchrequest

import (
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// DispatchRequest contains requested values and the recorded continuation binding.
// Only journal operations grant authority; these values confer none.
type DispatchRequest struct {
	BudgetIntent                                  policy.BudgetIntent
	Origin                                        *taskorigin.GatewayOrigin
	ConnectorContext                              *taskconnector.ConnectorContext
	ExpectedTeamSelection                         *teamcontract.Selection
	Root, TaskID, GeneratedTaskID, ResumeTask     string
	Provider                                      string
	Auto                                          bool
	Config                                        taskrequest.TaskConfig
	Cwd, BriefPath                                string
	BriefBytes                                    []byte
	Isolation, WorkspaceID, Base, WorkspaceBudget string
	WorkspaceBinding                              *taskworkspace.WorkspaceBinding
	Selection                                     supervisorconfiguration.AdmissionSelection
	TeamTarget                                    *taskteam.TeamTarget
	TeamContext                                   *taskteam.TeamContext
	ProjectRoot                                   string
	Remote                                        *taskremote.RemoteBinding
}
