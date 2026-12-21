package modelscope

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Custody(ctx context.Context, store *taskdir.Store, record inspectioncontract.RequestRecord) (execution.ProjectDirectory, error) {
	if record.Binding.DefinitionRevision != providercontract.ModelsRevision || record.Task.ConnectorContext == nil {
		return nil, nil
	}
	project, err := store.NewPathProjectCustody(ctx, *record.Task.ConnectorContext)
	if err != nil {
		return nil, err
	}
	return project, nil
}
