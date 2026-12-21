package dispatchrequest

import (
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Build(rootID, id, cwd string, brief []byte, request DispatchRequest) (taskspec.TaskRecord, error) {
	budget, err := policy.ResolveExecutionBudget(request.Provider, request.Config.Budget, request.BudgetIntent)
	if err != nil {
		return taskspec.TaskRecord{}, err
	}
	resolved := request.Config
	resolved.Budget = budget.String()
	return admissionrequest.BuildRequest(rootID, id, request.Provider, cwd, resolved, brief, nil)
}
