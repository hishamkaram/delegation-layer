package outputactivity_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestOutputActivityRequiresActualProviderStartAndNonemptyCapture(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, td.WriteRawFiles("Delegate preparation diagnostic", ""))
	activity, err := td.ReadOutputActivityContext(t.Context())
	testassert.Must(t, err)
	if activity != nil {
		t.Fatal("preparation bytes were called provider output")
	}
	td = taskfixture.Prepared(t, store.RootID, store.CreateTask)
	active := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, active.Release()) })
	testassert.Must(t, td.RecordStarted(0))
	testassert.Must(t, td.WriteRawFiles("", ""))
	activity, err = td.ReadOutputActivityContext(t.Context())
	testassert.Must(t, err)
	if activity != nil {
		t.Fatal("empty capture creation was called output")
	}
	testassert.Must(t, td.WriteRawFiles("partial bytes", "stderr bytes"))
	first := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	last := first.Add(time.Second)
	testassert.Must(t, os.Chtimes(filepath.Join(td.Dir, "raw", "stdout"), first, first))
	testassert.Must(t, os.Chtimes(filepath.Join(td.Dir, "raw", "stderr"), last, last))
	activity, err = td.ReadOutputActivityContext(t.Context())
	testassert.Must(t, err)
	if activity == nil || activity.LastProviderOutputAt != "2026-11-09T12:00:01Z" || activity.Source != "capture_metadata" {
		t.Fatalf("activity=%+v", activity)
	}
}
