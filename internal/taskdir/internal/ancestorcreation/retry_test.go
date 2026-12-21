package ancestorcreation_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/ancestorcreation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestBootstrapAncestorRetryBarrier(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	testassert.Must(t, err)
	target := filepath.Join(base, "new-ancestor", "child", "state")
	hook := stagefixture.Track(filepath.Base(base), "parent")
	if err = ancestorcreation.Create(context.Background(), target, hook); err == nil {
		t.Fatal("failed initial ancestor barrier ignored")
	}
	if _, err = os.Stat(filepath.Join(base, "new-ancestor")); err != nil {
		t.Fatal("failed before ancestor became visible")
	}
	testfiles.RequireAbsent(t, target)
	if err = ancestorcreation.Create(context.Background(), target, hook); err == nil {
		t.Fatal("retry ignored still-failing ancestor barrier")
	}
	testfiles.RequireAbsent(t, filepath.Join(base, "new-ancestor", "child"))
	hook.Recover()
	testassert.Must(t, ancestorcreation.Create(context.Background(), target, hook))
	repair := slices.Index(hook.Events(), "parent:"+filepath.Base(base))
	child := slices.Index(hook.Events(), "directory:child")
	if repair < 0 || child < 0 || repair >= child {
		t.Fatalf("retry omitted ancestor repair before new child: %v", hook.Events())
	}
}
