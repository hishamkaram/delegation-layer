package startcontention_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// retainedCleanup still owns a resource although its only cause is a busy lock.
type retainedCleanup struct{ cause error }

func (e *retainedCleanup) Error() string      { return "cleanup unresolved" }
func (e *retainedCleanup) Unwrap() error      { return e.cause }
func (e *retainedCleanup) AsCleanup(any) bool { return true }

func TestOnlyRequiresTheWholeErrorToBeAStartInProgress(t *testing.T) {
	contention := startcontention.InProgress(fmt.Errorf("%w: no startup record", task.ErrLockBusy))
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"none", nil, false},
		{"contention", contention, true},
		{"wrapped on its way up", fmt.Errorf("prepare supervisor: %w", contention), true},
		{"another busy lock", task.ErrLockBusy, false},
		{"beside a fault", errors.Join(contention, errors.New("close failed")), false},
		{"beside an unproven write", errors.Join(contention, prooferr.ErrUncertainDurability), false},
		{"beside a retained resource", &retainedCleanup{contention}, false},
		{"marked fault", startcontention.InProgress(task.ErrEvidenceFault), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := startcontention.Only(test.err); got != test.want {
				t.Fatalf("Only(%v) = %t", test.err, got)
			}
		})
	}
	if !errors.Is(contention, task.ErrLockBusy) {
		t.Fatal("a start in progress is no longer readable as lock contention")
	}
}
