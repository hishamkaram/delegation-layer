package sealedrunner

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Seal starts and seals the fixture task while its runner
// lease stays held, so publication remains with that runner.
func Seal(t *testing.T, td *taskdir.TaskDir) *taskdir.StartPermit {
	t.Helper()
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), td.RecordStarted(0), td.WriteRawFiles("answer\n", "")); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	return permit
}
