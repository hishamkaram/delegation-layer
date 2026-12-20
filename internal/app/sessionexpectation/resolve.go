package sessionexpectation

import (
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func FromRequest(req *taskspec.TaskRecord) tasksession.SessionExpectation {
	if req == nil || req.PriorSession == nil {
		return tasksession.SessionExpectation{}
	}
	return tasksession.SessionExpectation{Required: true, ID: req.PriorSession.ConversationID}
}
