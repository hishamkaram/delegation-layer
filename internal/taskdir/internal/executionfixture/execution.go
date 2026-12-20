package executionfixture

import (
	"testing"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func Consume[P interface{ Consume() error }](t *testing.T, prepare func(int64) (P, error)) P {
	t.Helper()
	p, err := prepare(0)
	testassert.Must(t, err)
	testassert.Must(t, p.Consume())
	return p
}

func Collect(t *testing.T, collect func(predicateref.PredicateRef) (*taskoutcome.OutcomeRecord, error, error)) *taskoutcome.OutcomeRecord {
	t.Helper()
	out, cleanup, err := collect(predicateref.FixturePredicateRef())
	if cleanup != nil || err != nil || out == nil {
		t.Fatalf("publish outcome = %+v cleanup=%v collect=%v", out, cleanup, err)
	}
	return out
}
