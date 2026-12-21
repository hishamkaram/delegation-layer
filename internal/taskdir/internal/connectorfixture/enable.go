package connectorfixture

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

type Root interface {
	EnableConnectorContext(context.Context, bool) error
	RootTokenContext(context.Context) (string, error)
}

func Enable(t *testing.T, store Root) string {
	t.Helper()
	testassert.Must(t, store.EnableConnectorContext(t.Context(), true))
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	return root
}
