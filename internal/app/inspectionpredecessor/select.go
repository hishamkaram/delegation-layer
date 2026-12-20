package inspectionpredecessor

import (
	"context"
	"errors"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Select selects the production successor factory
// for a prospective noninteractive exact-session continuation. Its admission
// compiled the candidate through Catalog.SuccessorCandidate from the immediate
// predecessor's immutable records, so the worker reads those records through
// its already open store and repeats the catalog's compatibility check. No
// predecessor resolution, recovery, or session handoff happens here. An
// admitted task reconstructs from its own record, and injected factories and
// interactive continuations keep their current preparation. A predecessor
// retired by task retention is a pure task.ErrTaskPruned.
func Select(ctx context.Context, store *taskdir.Store, req taskspec.TaskRecord, meta *metarecord.MetaRecord, catalog commonprovider.Catalog, useCatalog bool) (*metarecord.MetaRecord, error) {
	if !useCatalog || meta != nil || req.PriorSession == nil || req.RequestedConfig.Interactive {
		return nil, nil
	}
	predecessor, predecessorMeta, err := load(ctx, store, req.PriorSession.PredecessorTaskID)
	if err != nil {
		return nil, err
	}
	if err = catalog.ValidateContinuation(*predecessor, *predecessorMeta, req); err != nil {
		return nil, err
	}
	return predecessorMeta, nil
}

// load reads one predecessor's validated prepared
// records. The task store guards their task and root identities and owns the
// classification of a predecessor that disappeared: only one retired by task
// retention becomes task.ErrTaskPruned. A close fault is joined, so it is
// never mistaken for a pure retirement.
func load(ctx context.Context, store *taskdir.Store, id string) (request *taskspec.TaskRecord, meta *metarecord.MetaRecord, resultErr error) {
	td, err := store.OpenTask(id)
	if err != nil {
		return nil, nil, store.ClassifyTaskAbsence(ctx, id, err)
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	request, meta, err = td.PreparedRecords()
	if err != nil {
		return nil, nil, store.ClassifyTaskAbsence(ctx, id, err)
	}
	return request, meta, nil
}
