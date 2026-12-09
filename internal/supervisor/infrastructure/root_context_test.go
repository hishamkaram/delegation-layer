package infrastructure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func historicalRootContextFixture(t *testing.T) (*intentJournal, *taskdir.ReadOnlyStore, task.RootContextCoordinates, string, string) {
	t.Helper()
	journal, _ := journalFixture(t)
	intent := journalIntent(t, journal, 1)
	intent.Inputs.RootDevice++
	refreshIntentDigest(t, &intent)
	path := putHistoricalFixture(t, journal, intent)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), journal.pin.Root(), predicate.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	want := task.RootContextCoordinates{Device: intent.Inputs.RootDevice, Inode: intent.Inputs.RootInode}
	token, err := task.ConnectorRootToken(journal.pin.RootID(), want)
	if err != nil {
		t.Fatal(err)
	}
	return journal, reader, want, token, path
}

func TestFindHistoricalRootContext(t *testing.T) {
	journal, reader, want, token, path := historicalRootContextFixture(t)
	got, found, err := FindHistoricalRootContext(t.Context(), reader, token)
	if err != nil || !found || got != want {
		t.Fatalf("historical coordinates: got=%v found=%v err=%v", got, found, err)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	currentToken, err := task.ConnectorRootToken(journal.pin.RootID(), task.RootContextCoordinates{Device: journal.pin.Device(), Inode: journal.pin.Inode()})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err = FindHistoricalRootContext(t.Context(), reader, currentToken); err != nil || found {
		t.Fatalf("unrecorded current coordinates: found=%v err=%v", found, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(unchanged) != string(after) {
		t.Fatalf("passive lookup changed intent: %v", err)
	}
	if err = os.WriteFile(filepath.Join(journal.pin.Root(), "infrastructure", intentName(2)), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err = FindHistoricalRootContext(t.Context(), reader, token); found || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("matched history concealed malformed record: found=%v err=%v", found, err)
	}
}

// historicalReadCancel ends the observation at its first context check inside
// readHistoricalRootContext, after the intent names were already enumerated.
type historicalReadCancel struct {
	context.Context
	fired atomic.Bool
}

func (c *historicalReadCancel) Err() error {
	if c.fired.Load() {
		return context.Canceled
	}
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, ".readHistoricalRootContext") {
			c.fired.Store(true)
			return context.Canceled
		}
		if !more {
			return c.Context.Err()
		}
	}
}

// Regression (#212): an observation that ended while reading a historical
// startup intent was joined with ErrEvidenceFault and blamed on the history.
func TestFindHistoricalRootContextKeepsInterruption(t *testing.T) {
	_, reader, _, token, _ := historicalRootContextFixture(t)
	ctx := &historicalReadCancel{Context: t.Context()}
	_, found, err := FindHistoricalRootContext(ctx, reader, token)
	if !ctx.fired.Load() {
		t.Fatal("observation never reached the historical intent read")
	}
	if found || !task.ContextInterruptionOnly(err) {
		t.Fatalf("ended historical read: found=%v err=%v, want pure interruption", found, err)
	}
}

type failingIntentReader struct {
	ownerRecordReader
	err error
}

func (failingIntentReader) names(context.Context) ([]string, error) {
	return []string{intentName(1)}, nil
}

func (r failingIntentReader) read(context.Context, string) (StartupIntent, error) {
	return StartupIntent{}, r.err
}

// Pure interruptions pass through; any concrete cause keeps the evidence fault.
func TestHistoricalRootContextReadFaultPrecedence(t *testing.T) {
	journal, _, _, token, _ := historicalRootContextFixture(t)
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded)} {
		_, found, err := findHistoricalRootContext(t.Context(), failingIntentReader{err: cause}, journal.pin, token)
		if found || !task.ContextInterruptionOnly(err) {
			t.Fatalf("interruption %v became %v", cause, err)
		}
	}
	for _, cause := range []error{os.ErrPermission, errors.Join(context.Canceled, os.ErrPermission)} {
		_, found, err := findHistoricalRootContext(t.Context(), failingIntentReader{err: cause}, journal.pin, token)
		if found || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrPermission) {
			t.Fatalf("concrete fault %v lost its evidence fault: %v", cause, err)
		}
	}
}
