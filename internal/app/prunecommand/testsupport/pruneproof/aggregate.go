package pruneproof

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"

	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// NamesAll reports whether every text names a node of err.
func NamesAll(err error, texts ...string) bool {
	for _, text := range texts {
		if !prooferr.AnyErrorNode(err, func(node error) bool { return node.Error() == text }) {
			return false
		}
	}
	return true
}

// RequireUncertain requires the aggregate prune error to keep
// its first public fact and every diagnostic, decided only as uncertain: no
// retirement conflict and no evidence class is attached beside the failed
// proof.
func RequireUncertain(t *testing.T, err error, id, reason string, diagnostics ...string) {
	t.Helper()
	causeassert.Require(t, "prune error", err, prooferr.ErrUncertainDurability)
	causeassert.Reject(t, "prune error", err, taskretirement.ErrTaskRetirementConflict, taskfault.ErrIdentityMismatch, task.ErrEvidenceFault)
	for _, text := range diagnostics {
		if !prooferr.AnyErrorNode(err, func(node error) bool { return strings.Contains(node.Error(), text) }) {
			t.Fatalf("prune error = %v; lost diagnostic %q", err, text)
		}
	}
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || fact.ResourceID != id || fact.ReasonCode != reason || fact.NextAction != prunepolicy.NextReport {
		t.Fatalf("prune fact = %+v; want task %s with %s", fact, id, reason)
	}
}
