package storefixture

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func Open[S io.Closer](t *testing.T, initStore func(string) (S, error)) S {
	t.Helper()
	s, err := initStore(filepath.Join(t.TempDir(), "state"))
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, s.Close()) })
	return s
}

// TasksDir creates the private tasks directory, which InitStore leaves to the
// first CreateTask.
func TasksDir(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "tasks")
	testassert.Must(t, os.Mkdir(dir, 0o700))
	return dir
}

func ReadOnly[R io.Closer](t *testing.T, root string, open func(context.Context, string, predicate.Registry) (R, error)) R {
	t.Helper()
	reader, err := open(t.Context(), root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	return reader
}

func Close(t testing.TB, s io.Closer) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Error(err)
	}
}
