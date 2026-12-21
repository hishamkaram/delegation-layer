package cleanup

import (
	"fmt"
	"os"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// Deferred cleanup must not turn a failed fixture observation into success.
type Result struct{ failed atomic.Bool }

func (r *Result) Report(err error) {
	if err != nil {
		r.failed.Store(true)
		fmt.Fprintf(os.Stderr, "fixture cleanup: %v\n", err)
	}
}

func (r *Result) CloseStore(s *taskdir.Store) {
	if s != nil {
		r.Report(s.Close())
	}
}

func (r *Result) CloseTask(t *taskdir.TaskDir) {
	if t != nil {
		r.Report(t.Close())
	}
}

func (r *Result) CloseLock(l *filelease.LockFile) {
	if l != nil {
		r.Report(l.Close())
	}
}

// Exit preserves the command's first failure and reports cleanup failure on success.
func (r *Result) Exit(code int) int {
	if r.failed.Load() && code == 0 {
		return 1
	}
	return code
}
