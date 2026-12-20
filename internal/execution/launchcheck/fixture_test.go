package launchcheck_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type binderTaskFixture struct {
	td     *taskdir.TaskDir
	permit *taskdir.StartPermit
	plan   execution.Plan
}

// binderTask selects an owned TMPDIR so unexpected executable staging is observable.
func binderTask(t *testing.T) (binderTaskFixture, string) {
	t.Helper()
	temporary, err := filepath.EvalSymlinks(t.TempDir())
	runfixture.Require(t, err)
	td, permit, plan, _ := runfixture.Task(t, "echo")
	plan.Environment = append(slices.Clone(plan.Environment), "TMPDIR="+temporary)
	return binderTaskFixture{td: td, permit: permit, plan: plan}, temporary
}

func assertNoTaskViews(t *testing.T, temporary string) {
	t.Helper()
	entries, err := os.ReadDir(temporary)
	runfixture.Require(t, err)
	if len(entries) != 0 {
		t.Fatalf("verified views remain in %s: %v", temporary, entries)
	}
}
