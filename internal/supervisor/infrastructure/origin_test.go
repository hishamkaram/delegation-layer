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
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/rootcontext"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func historicalRootContextFixture(t *testing.T) (*intentJournal, *taskdir.ReadOnlyStore, taskrootbinding.RootContextCoordinates, string, string) {
	t.Helper()
	journal, _ := journalFixture(t)
	intent := journalIntent(t, journal, 1)
	intent.Inputs.RootDevice++
	startupfixture.RefreshIntentDigest(t, &intent)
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
	want := taskrootbinding.RootContextCoordinates{Device: intent.Inputs.RootDevice, Inode: intent.Inputs.RootInode}
	token, err := taskrootbinding.ConnectorRootToken(journal.pin.RootID(), want)
	if err != nil {
		t.Fatal(err)
	}
	return journal, reader, want, token, path
}

func TestFindHistoricalRootContext(t *testing.T) {
	journal, reader, want, token, path := historicalRootContextFixture(t)
	got, found, err := rootcontext.FindHistoricalRootContext(t.Context(), reader, token)
	if err != nil || !found || got != want {
		t.Fatalf("historical coordinates: got=%v found=%v err=%v", got, found, err)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	currentToken, err := taskrootbinding.ConnectorRootToken(journal.pin.RootID(), taskrootbinding.RootContextCoordinates{Device: journal.pin.Device(), Inode: journal.pin.Inode()})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err = rootcontext.FindHistoricalRootContext(t.Context(), reader, currentToken); err != nil || found {
		t.Fatalf("unrecorded current coordinates: found=%v err=%v", found, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(unchanged) != string(after) {
		t.Fatalf("passive lookup changed intent: %v", err)
	}
	if err = os.WriteFile(filepath.Join(journal.pin.Root(), "infrastructure", recordpath.IntentName(2)), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err = rootcontext.FindHistoricalRootContext(t.Context(), reader, token); found || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("matched history concealed malformed record: found=%v err=%v", found, err)
	}
}

func TestProveHistoricalRootContextWithholdsUnprovenOrigin(t *testing.T) {
	journal, reader, origin, token, _ := historicalRootContextFixture(t)
	reader.SetFaultInjector(&journalBarrierFault{directory: filepath.Join(journal.pin.Root(), "infrastructure")})
	withUnprovenJournal(journal, func() {
		got, found, err := rootcontext.FindHistoricalRootContext(t.Context(), reader, token)
		if err != nil || !found || got != origin {
			t.Fatalf("passive origin = %v found=%v err=%v", got, found, err)
		}
		proven, err := rootcontext.ProveHistoricalRootContext(t.Context(), journal.store, journal.pin, origin)
		requireUnproven(t, "startup origin", err)
		if proven {
			t.Fatal("failed proof returned a matching startup origin")
		}
	})
	if proven, err := rootcontext.ProveHistoricalRootContext(t.Context(), journal.store, journal.pin, origin); err != nil || !proven {
		t.Fatalf("startup origin after recovery: proven=%v err=%v", proven, err)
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
	_, found, err := rootcontext.FindHistoricalRootContext(ctx, reader, token)
	if !ctx.fired.Load() {
		t.Fatal("observation never reached the historical intent read")
	}
	if found || !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended historical read: found=%v err=%v, want pure interruption", found, err)
	}
}

type failingIntentReader struct {
	startupread.OwnerReader
	err error
}

func (failingIntentReader) Names(context.Context) ([]string, error) {
	return []string{recordpath.IntentName(1)}, nil
}

func (r failingIntentReader) ReadIntent(context.Context, string) (infrastartup.StartupIntent, error) {
	return infrastartup.StartupIntent{}, r.err
}

// Pure interruptions pass through; any concrete cause keeps the evidence fault.
func TestHistoricalRootContextReadFaultPrecedence(t *testing.T) {
	journal, _, _, token, _ := historicalRootContextFixture(t)
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, errors.Join(context.Canceled, context.DeadlineExceeded)} {
		_, found, err := startupread.FindOrigin(t.Context(), failingIntentReader{err: cause}, journal.pin, token)
		if found || !prooferr.ContextInterruptionOnly(err) {
			t.Fatalf("interruption %v became %v", cause, err)
		}
	}
	for _, cause := range []error{os.ErrPermission, errors.Join(context.Canceled, os.ErrPermission)} {
		_, found, err := startupread.FindOrigin(t.Context(), failingIntentReader{err: cause}, journal.pin, token)
		if found || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrPermission) {
			t.Fatalf("concrete fault %v lost its evidence fault: %v", cause, err)
		}
	}
}
