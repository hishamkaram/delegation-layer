package pathfixture

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
)

func Options(t *testing.T, fixture teamfixture.Fixture) dispatchscope.DispatchOptions {
	t.Helper()
	options := teamfixture.Options(t, fixture)
	options.OpenStore = func(root string, _ bool) (*taskdir.Store, error) { return taskdir.OpenStore(root) }
	options.Resources = resourcefixture.New(t, resourceadmission.Scope{}, nil, resourcefixture.Clear(time.Now()))
	return options
}
