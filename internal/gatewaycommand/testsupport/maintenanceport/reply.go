package maintenanceport

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
)

type Reply struct {
	Request  nativeupgrade.NativeMaintenanceRequest
	Observed nativeupgrade.NativeTransition
	Cause    error
}

func (*Reply) ValidateUpgrade(ctx context.Context) error { return ctx.Err() }

func (m *Reply) Ensure(ctx context.Context, request nativeupgrade.NativeMaintenanceRequest) (nativeupgrade.NativeTransition, error) {
	m.Request = request
	return m.Observed, errors.Join(m.Cause, ctx.Err())
}
