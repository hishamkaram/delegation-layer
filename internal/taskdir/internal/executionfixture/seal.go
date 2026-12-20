package executionfixture

import (
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

type sealable[P any] interface {
	PrepareStart(int64) (P, error)
	RecordStarted(int64) error
	WriteRawFiles(string, string) error
	Seal(string, int, string, predicateref.PredicateRef) (*exitrecord.ProviderExitRecord, error)
}

type permit interface {
	Consume() error
	Release() error
}

func Seal[P permit](t *testing.T, td sealable[P]) {
	t.Helper()
	start := Consume(t, td.PrepareStart)
	testassert.Must(t, td.RecordStarted(0))
	testassert.Must(t, td.WriteRawFiles("answer\n", ""))
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, start.Release())
}

func WithAnswer[P permit, D interface {
	sealable[P]
	io.Closer
}](t *testing.T, rootID string, create func(string, *taskspec.TaskRecord, []byte, *taskmeta.MetaRecord) (D, error), answer string) D {
	t.Helper()
	td := taskfixture.Prepared(t, rootID, create)
	p := Consume(t, td.PrepareStart)
	t.Cleanup(func() {
		if releaseErr := p.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	testassert.Must(t, td.RecordStarted(1))
	testassert.Must(t, td.WriteRawFiles(answer, "diagnostic\n"))
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, p.Release())
	return td
}
