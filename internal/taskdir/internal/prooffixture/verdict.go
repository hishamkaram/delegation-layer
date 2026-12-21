package prooffixture

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// RequireNoClass requires a failed proof's result to carry no
// competing class, checked by raw identity: no evidence fault, conflict or
// absence beside uncertain durability.
func RequireNoClass(t *testing.T, label string, err error) {
	t.Helper()
	causeassert.Reject(t, label, err, task.ErrEvidenceFault, task.ErrRequestConflict, taskfault.ErrIdentityMismatch, os.ErrNotExist)
}
