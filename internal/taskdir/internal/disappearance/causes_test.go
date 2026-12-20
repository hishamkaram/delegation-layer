package disappearance

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestTaskDisappearanceAdmitsOnlyAbsenceCauses(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"plain absence", fs.ErrNotExist, true},
		{"evidence fault over absence", fmt.Errorf("%w: entry is not a private directory: %w", task.ErrEvidenceFault, fs.ErrNotExist), true},
		{"bare evidence fault", fmt.Errorf("%w: digest mismatch", task.ErrEvidenceFault), false},
		{"evidence fault joined to a concrete fault", errors.Join(fmt.Errorf("%w: digest mismatch", task.ErrEvidenceFault), fs.ErrNotExist), false},
		{"evidence fault over absence and I/O", fmt.Errorf("%w: read: %w", task.ErrEvidenceFault, errors.Join(fs.ErrNotExist, errors.New("injected I/O fault"))), false},
		{"identity mismatch", errors.Join(taskfault.ErrIdentityMismatch, fs.ErrNotExist), false},
		{"cancellation", fmt.Errorf("%w: %w", task.ErrEvidenceFault, errors.Join(fs.ErrNotExist, context.Canceled)), false},
		{"concrete fault", errors.New("injected I/O fault"), false},
	} {
		if got := Only(test.err); got != test.want {
			t.Errorf("%s: taskDisappearance = %t, want %t", test.name, got, test.want)
		}
	}
}
