package identity

import (
	"github.com/hishamkaram/delegation-layer/internal/app/sessionexpectation"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observer(profile providerprofile.PreparedProfile, req taskspec.TaskRecord, td *taskdir.TaskDir) (exectransport.IdentityObserver, error) {
	if profile.Identity == nil {
		return nil, nil
	}
	return profile.Identity(sessionexpectation.FromRequest(&req), func(identity tasksession.SessionIdentity) error {
		return td.RecordProviderIdentity(identity)
	})
}
