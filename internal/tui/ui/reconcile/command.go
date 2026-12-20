package reconcile

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
)

func Scoped(a app.Arguments, command ...string) []string {
	result := []string{"delegate", "--root", a.Root}
	return append(result, command...)
}
