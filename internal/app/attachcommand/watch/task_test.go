package watch_test

import (
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/attachcommand/watch"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
)

func TestOnlyAnAbsentTaskIsCalledMissing(t *testing.T) {
	id := strings.Repeat("a", 32)
	for name, test := range map[string]struct {
		err               error
		code, stage, next string
	}{
		"task":     {os.ErrNotExist, "task_not_found", "task", "check_task_id"},
		"receiver": {&attach.EmitError{Cause: os.ErrNotExist}, "observation_failed", "output", "stop_and_report"},
		"input":    {&input.ReadError{Cause: os.ErrNotExist}, "observation_failed", "input", "stop_and_report"},
	} {
		got, exit := watch.Describe(id, test.err)
		if got.Code != test.code || got.Stage != test.stage || got.NextAction != test.next || exit != 1 {
			t.Errorf("%s: exit %d, %+v", name, exit, got)
		}
	}
}
