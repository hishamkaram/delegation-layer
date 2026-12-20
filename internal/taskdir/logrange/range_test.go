package logrange_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
)

func TestLogRangeLiveAppendAndSealCursorContinuity(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	permit := executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	first := []byte{0, 255, 'x', 'y'}
	_, err = writer.Write(first)
	testassert.Must(t, err)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	range1, err := reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 0, 2, "")
	testassert.Must(t, err)
	if !bytes.Equal(range1.Data, first[:2]) || range1.Length != 2 || range1.Sealed || range1.WholeSHA256 != "" || range1.RangeSHA256 != taskdigest.ComputeSHA256(first[:2]) {
		t.Fatalf("live range: %+v", range1)
	}
	_, err = writer.Write([]byte("z"))
	testassert.Must(t, err)
	range2, err := reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 2, logrange.MaxBytes, range1.Cursor)
	testassert.Must(t, err)
	if !bytes.Equal(range2.Data, []byte{'x', 'y', 'z'}) {
		t.Fatalf("appended bytes: %q", range2.Data)
	}
	testassert.Must(t, writer.Close())
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	sealed, err := reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 5, logrange.MaxBytes, range2.Cursor)
	testassert.Must(t, err)
	if !sealed.Sealed || len(sealed.Data) != 0 || sealed.WholeSHA256 != taskdigest.ComputeSHA256(append(first, 'z')) {
		t.Fatalf("sealed EOF: %+v", sealed)
	}
}

func TestLogRangeRefusesReplacementTruncationAndForeignCursor(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	path := filepath.Join(td.Dir, "raw", "stdout")
	testassert.Must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.Must(t, os.WriteFile(path, []byte("original"), 0o600))
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observed, err := reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 0, 2, "")
	testassert.Must(t, err)
	if _, err = reader.ReadTaskLogRange(t.Context(), td.TaskID, "stderr", 2, 2, observed.Cursor); !errors.Is(err, logrange.ErrCursor) {
		t.Fatalf("foreign stream cursor: %v", err)
	}
	testassert.Must(t, os.Truncate(path, 3))
	if _, err = reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 2, 2, observed.Cursor); !errors.Is(err, logrange.ErrTruncated) {
		t.Fatalf("truncation: %v", err)
	}
	testassert.Must(t, os.Rename(path, path+".old"))
	testassert.Must(t, os.WriteFile(path, []byte("replacement"), 0o600))
	if _, err = reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 2, 2, observed.Cursor); !errors.Is(err, logrange.ErrObjectReplaced) {
		t.Fatalf("replacement: %v", err)
	}
	for _, limit := range []int64{0, -1, logrange.MaxBytes + 1} {
		if _, err = reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 0, limit, ""); err == nil {
			t.Fatalf("accepted limit %d", limit)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = reader.ReadTaskLogRange(ctx, td.TaskID, "stdout", 0, 1, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
}

func TestLogRangeReadsOnlyRequestedBytesAndKeepsSealDigestAsExpectedMetadata(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	permit := executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	_, err = writer.Write([]byte("original"))
	testassert.Must(t, err)
	testassert.Must(t, writer.Close())
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	// Corruption outside the selected range must not cause a hidden whole-file
	// scan. Full evidence consumers still reject it through their existing API.
	testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "raw", "stdout"), []byte("oriOTHER"), 0o600))
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observed, err := reader.ReadTaskLogRange(t.Context(), td.TaskID, "stdout", 0, 3, "")
	testassert.Must(t, err)
	if string(observed.Data) != "ori" || observed.WholeSHA256 != taskdigest.ComputeSHA256([]byte("original")) || observed.RangeSHA256 != taskdigest.ComputeSHA256([]byte("ori")) {
		t.Fatalf("bounded observation: %+v", observed)
	}
	if _, err = td.LogDescriptors(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("full evidence validation lost corruption check: %v", err)
	}
}
