package taskread_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func nativeReader(t *testing.T) (*taskdir.Store, taskread.Reader, string) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if operationErr := store.EnableConnectorContext(t.Context(), true); operationErr != nil {
		t.Fatal(operationErr)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, taskread.Reader{Store: reader, Registry: predicate.Default(), Environment: []string{"XDG_CACHE_HOME=" + t.TempDir(), "HOME=" + t.TempDir()}}, root
}

func TestTaskReadLocalTaskHasNoForgedOriginAndExactResultBytes(t *testing.T) {
	store, reader, root := nativeReader(t)
	td, request := testsupport.NewAppTaskInStore(t, store, strings.Repeat("a", 32), true, nil)
	outcome, err := tasklifecycle.CollectAttemptContext(t.Context(), td, task.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	shown, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: request.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if shown.Task == nil || shown.Task.Request.Origin != nil || shown.Task.Request.TaskID != request.TaskID {
		t.Fatalf("local task attribution changed: %+v", shown)
	}
	var reconstructed []byte
	for offset := int64(0); ; {
		page, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Result, ExpectedRoot: root, TaskID: request.TaskID, Descriptor: &outcome.Payload, Offset: offset, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		if page.ResultRange == nil || page.ResultRange.Offset != offset {
			t.Fatalf("missing exact range: %+v", page)
		}
		reconstructed = append(reconstructed, page.ResultRange.Data...)
		offset = page.ResultRange.NextOffset
		if page.ResultRange.EOF {
			break
		}
	}
	if !bytes.Equal(reconstructed, []byte("answer\n")) || int64(len(reconstructed)) != outcome.Payload.Length || task.ComputeSHA256(reconstructed) != outcome.Payload.SHA256 {
		t.Fatalf("result ranges changed original bytes: %q %+v", reconstructed, outcome.Payload)
	}
}

func TestTaskHistoryCursorExcludesRemoteRowsAndDoesNotRepeat(t *testing.T) {
	store, reader, root := nativeReader(t)
	first := strings.Repeat("a", 32)
	second := strings.Repeat("b", 32)
	testsupport.NewAppTaskInStore(t, store, first, false, nil)
	testsupport.NewAppTaskInStore(t, store, second, false, nil)
	remote, err := store.OpenRemoteReferenceContext(t.Context(), strings.Repeat("c", 32), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Close(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		page, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.List, ExpectedRoot: root, Cursor: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if page.History == nil || len(page.History.Entries) != 1 {
			t.Fatalf("unexpected local history page: %+v", page.History)
		}
		id := page.History.Entries[0].TaskID
		if (id != first && id != second) || seen[id] {
			t.Fatalf("remote or repeated task in local history: %s", id)
		}
		seen[id] = true
		if page.History.EOF {
			if page.History.NextCursor != "" || page.History.Complete == page.History.Progress.Incomplete {
				t.Fatalf("history completeness lost indexing state: %+v", page.History)
			}
			break
		}
		cursor = page.History.NextCursor
	}
	if len(seen) != 2 {
		t.Fatalf("local history omitted a known local task: %v", seen)
	}
}

func TestTaskReadRejectsWrongRootAndUnknownTask(t *testing.T) {
	_, reader, root := nativeReader(t)
	for _, test := range []struct {
		root string
		code taskread.Code
	}{{strings.Repeat("f", 64), taskread.RootMismatch}, {root, taskread.TaskNotFound}} {
		_, _, err := reader.Read(t.Context(), taskread.Request{Operation: taskread.Show, ExpectedRoot: test.root, TaskID: strings.Repeat("a", 32)})
		var failure *taskread.Error
		if !errors.As(err, &failure) || failure.Code != test.code {
			t.Fatalf("wrong refusal: %v want %s", err, test.code)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := reader.Read(ctx, taskread.Request{Operation: taskread.Show, ExpectedRoot: root, TaskID: strings.Repeat("a", 32)})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("read ignored cancellation: %v", err)
	}
}
