package connectorread

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

func Resolve(ctx context.Context, reader *taskdir.ReadOnlyStore, id string) error {
	refused, err := reader.ReadDurableNamespaceRefusalContext(ctx, id)
	if refused || err != nil {
		return err
	}
	return reader.ReadConnectorExecutionClosureContext(ctx, id)
}
