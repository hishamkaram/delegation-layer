package checkpointcase

import (
	"context"
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"

	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Harness struct {
	Bind     workspacecase.Bind
	Complete func(workspacecase.Inputs, *taskdir.Store, string) error
	Run      func([]string, io.Writer, io.Writer, *workspacecase.Inputs) int
	Admit    func(context.Context, commandinput.Values, workspacecase.Inputs, workspacesubmission.OperationOptions) commandcapture.Result
}
type Fixture struct {
	operationqueue.Fixture
	harness Harness
}

func (h Harness) New(t *testing.T) Fixture {
	t.Helper()
	return Fixture{operationqueue.New(t, h.Bind), h}
}

func (h Harness) In(t *testing.T, repository lineagefixture.Repository) Fixture {
	t.Helper()
	return Fixture{operationqueue.In(t, h.Bind, repository), h}
}

func (h Harness) OwnerRelease(t *testing.T) (Fixture, bool) {
	t.Helper()
	queue, child := operationqueue.OwnerRelease(t, h.Bind)
	return Fixture{queue, h}, child
}
