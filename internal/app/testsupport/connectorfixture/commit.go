package connectorfixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Commit(t *testing.T, td *taskdir.TaskDir, answer string) *taskoutcome.OutcomeRecord {
	t.Helper()

	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := permit.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles(answer, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	outcome, cleanupErr, err := td.Finalize(predicateref.FixturePredicateRef())
	if err = errors.Join(err, cleanupErr, permit.Release()); err != nil {
		t.Fatal(err)
	}
	return outcome
}
