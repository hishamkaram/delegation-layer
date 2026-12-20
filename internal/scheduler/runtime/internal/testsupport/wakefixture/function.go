package wakefixture

import (
	"context"
)

type Func func(context.Context) error

func (w Func) Wait(ctx context.Context) error { return w(ctx) }
