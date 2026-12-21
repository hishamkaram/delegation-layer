package schedulefixture

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
)

type Backend struct {
	Response         app.OperationResult
	Requested        []app.Arguments
	Reads, Mutations int
}

func (b *Backend) Schedules(_ context.Context, a app.Arguments) app.OperationResult {
	b.Requested = append(b.Requested, a)
	b.Reads++
	return b.Response
}

func (b *Backend) ScheduleMutation(a app.Arguments) app.OperationResult {
	b.Requested = append(b.Requested, a)
	b.Mutations++
	return b.Response
}
