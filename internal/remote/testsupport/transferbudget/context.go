// Package transferbudget gives transfer tests the deadline of a real transfer.
package transferbudget

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
)

// Context carries the deadline of every remote transfer in production. A context
// without one gets the task store's short fallback instead, which then also
// bounds the file bytes copied inside a journal transaction.
func Context(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), remote.DefaultTransferTimeout)
	t.Cleanup(cancel)
	return ctx
}
