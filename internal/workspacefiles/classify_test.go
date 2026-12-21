package workspacefiles

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// A failed proof establishes no other class: a cause that also reads as
// absent, denied or mismatched is classified as changed and retryable, and
// keeps the uncertainty for local inspection.
func TestClassifyNeverDecidesAClassBesideUncertainDurability(t *testing.T) {
	for name, cause := range map[string]error{
		"absent":     fs.ErrNotExist,
		"denied":     fs.ErrPermission,
		"mismatched": taskfault.ErrIdentityMismatch,
	} {
		t.Run(name, func(t *testing.T) {
			var typed *Error
			err := classify("root_guard", errors.Join(prooferr.ErrUncertainDurability, cause))
			if !errors.As(err, &typed) || typed.Code != Changed || !typed.Retryable || !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("classified uncertain %s cause = %#v; want changed and retryable with the uncertainty kept", name, err)
			}
		})
	}
}
