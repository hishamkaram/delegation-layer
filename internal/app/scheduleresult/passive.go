package scheduleresult

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ReadAtRoot(ctx context.Context, root, expectedRootID string, registry func() predicate.Registry, cleanup func(error) error, o scheduleoccurrence.Occurrence) (result scheduleoccurrence.ResultFact, resultErr error) {
	result = scheduleoccurrence.ResultFact{TaskID: o.TaskID, ObservedAt: time.Now().UTC(), Verdict: "unknown"}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return result, err
	}
	defer func() { resultErr = cleanup(errors.Join(resultErr, reader.Close())) }()
	if reader.RootID() != expectedRootID {
		return result, runfailure.ErrRootIdentity
	}
	return Read(ctx, reader, o)
}
