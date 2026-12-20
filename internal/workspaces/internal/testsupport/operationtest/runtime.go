// Package operationtest provides shared workspace helper fixtures and injected store faults for tests.
package operationtest

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var ErrUnavailable = errors.New("fixture runtime unavailable")

// This boundary failure lets release recovery prove that the durable release
// precedes removal preparation, without depending on an installed runner.
type UnavailableRuntime struct{}

func (UnavailableRuntime) ManagedRunner() (string, error) {
	return "", ErrUnavailable
}

func (UnavailableRuntime) PrepareManaged(context.Context, *taskdir.Store, string) (string, *pueue.Client, error) {
	return "", nil, ErrUnavailable
}

func (UnavailableRuntime) OpenSaved(context.Context, *taskdir.Store, supervisorref.SupervisorRef, infrabinding.SavedBindingSource) (*pueue.Client, error) {
	return nil, ErrUnavailable
}
