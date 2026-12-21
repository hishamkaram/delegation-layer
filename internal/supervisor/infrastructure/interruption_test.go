package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/waitinventory"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Issue #221: a startup-evidence read that a context ended did not complete a
// validated observation. Only concrete causes are evidence faults.
var (
	startupEvidenceInterruptions = []error{
		context.Canceled,
		context.DeadlineExceeded,
		errors.Join(context.Canceled, context.DeadlineExceeded),
		fmt.Errorf("wrapped: %w", context.DeadlineExceeded),
	}
	startupEvidenceConcreteFaults = []error{
		os.ErrNotExist,
		os.ErrPermission,
		errors.Join(os.ErrNotExist, context.Canceled),
		errors.Join(os.ErrPermission, context.DeadlineExceeded),
	}
)

func requirePureInterruption(t *testing.T, site string, cause, err error) {
	t.Helper()
	if !prooferr.ContextInterruptionOnly(err) || errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, cause) {
		t.Fatalf("%s: interruption %v became %v", site, cause, err)
	}
}

func requireEvidenceFault(t *testing.T, site string, cause, err error) {
	t.Helper()
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, cause) {
		t.Fatalf("%s: concrete fault %v lost its evidence fault: %v", site, cause, err)
	}
}

func TestStartupEvidenceFaultPartitions(t *testing.T) {
	if err := recordpath.EvidenceFault(nil); err != nil {
		t.Fatalf("successful read became %v", err)
	}
	for _, cause := range startupEvidenceInterruptions {
		requirePureInterruption(t, "helper", cause, recordpath.EvidenceFault(cause))
	}
	for _, cause := range startupEvidenceConcreteFaults {
		requireEvidenceFault(t, "helper", cause, recordpath.EvidenceFault(cause))
	}
}

// failNthIntentReader fails the nth intent read (counted from 1) and serves the
// real journal otherwise, so earlier reads in the same scan still succeed.
type failNthIntentReader struct {
	startupread.OwnerReader
	fail  int
	err   error
	reads *atomic.Int32
}

func (r failNthIntentReader) ReadIntent(ctx context.Context, name string) (infrastartup.StartupIntent, error) {
	if int(r.reads.Add(1)) == r.fail {
		return infrastartup.StartupIntent{}, r.err
	}
	return r.OwnerReader.ReadIntent(ctx, name)
}

func TestLatestPinnedIntentKeepsInterruption(t *testing.T) {
	fixture := ownerJournal(t)
	journalRecords(t, fixture.journal, func(_ *taskdir.ControlTransaction, real transactionread.Reader) {
		for _, cause := range startupEvidenceInterruptions {
			reader := failNthIntentReader{OwnerReader: real, fail: 1, err: cause, reads: new(atomic.Int32)}
			_, found, err := startupread.LatestPinnedIntent(t.Context(), reader, fixture.journal.pin)
			if found {
				t.Fatal("interrupted read reported an intent")
			}
			requirePureInterruption(t, "latestPinnedIntent", cause, err)
		}
		for _, cause := range startupEvidenceConcreteFaults {
			reader := failNthIntentReader{OwnerReader: real, fail: 1, err: cause, reads: new(atomic.Int32)}
			_, _, err := startupread.LatestPinnedIntent(t.Context(), reader, fixture.journal.pin)
			requireEvidenceFault(t, "latestPinnedIntent", cause, err)
		}
	})
}

// The latest read succeeds; the interruption reaches the later historical scan.
func TestValidateIntentAppendScanKeepsInterruption(t *testing.T) {
	fixture := ownerJournal(t)
	next := journalIntent(t, fixture.journal, 2)
	journalRecords(t, fixture.journal, func(_ *taskdir.ControlTransaction, real transactionread.Reader) {
		check := func(cause error) error {
			reads := new(atomic.Int32)
			err := startupread.ValidateAppend(t.Context(), failNthIntentReader{OwnerReader: real, fail: 2, err: cause, reads: reads}, fixture.journal.pin, next)
			if reads.Load() != 2 {
				t.Fatalf("append validation stopped before its historical scan: reads=%d", reads.Load())
			}
			return err
		}
		for _, cause := range startupEvidenceInterruptions {
			requirePureInterruption(t, "validateIntentAppend", cause, check(cause))
		}
		for _, cause := range startupEvidenceConcreteFaults {
			requireEvidenceFault(t, "validateIntentAppend", cause, check(cause))
		}
	})
}

func TestNamedStartupEvidenceKeepsInterruption(t *testing.T) {
	fixture := ownerJournal(t)
	writeOwnerEvidenceFixture(t, fixture.journal, recordpath.AssumptionName(1), fixture.assumption)
	journalRecords(t, fixture.journal, func(_ *taskdir.ControlTransaction, real transactionread.Reader) {
		stages := map[string]func(error) startupread.OwnerReader{
			"intent": func(cause error) startupread.OwnerReader {
				return failNthIntentReader{OwnerReader: real, fail: 1, err: cause, reads: new(atomic.Int32)}
			},
			"settlement evidence": func(cause error) startupread.OwnerReader {
				return missingSettlementEvidenceReader{OwnerReader: real, missing: "assumption", fault: cause}
			},
		}
		for stage, reader := range stages {
			for _, cause := range startupEvidenceInterruptions {
				err := startupsettlement.ValidateNamedEvidence(t.Context(), reader(cause), fixture.journal.pin, recordpath.AssumptionName(1))
				requirePureInterruption(t, "named evidence "+stage, cause, err)
			}
			for _, cause := range startupEvidenceConcreteFaults {
				err := startupsettlement.ValidateNamedEvidence(t.Context(), reader(cause), fixture.journal.pin, recordpath.AssumptionName(1))
				requireEvidenceFault(t, "named evidence "+stage, cause, err)
			}
		}
	})
}

func TestObserveHistoricalCustodianKeepsInterruption(t *testing.T) {
	j, lease := journalFixture(t)
	intent := liveJournalIntent(t, j)
	requireJournalPut(t, j, lease, intent)
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	journalRecords(t, j, func(tx *taskdir.ControlTransaction, real transactionread.Reader) {
		for _, cause := range startupEvidenceInterruptions {
			reader := faultingWaitHistoryReader{OwnerReader: real, failure: cause}
			err = waitinventory.ObserveCustodians(t.Context(), transactionread.Borrow(tx), reader, j.pin, current, waitinventory.Pending)
			requirePureInterruption(t, "historical custodian", cause, err)
		}
		for _, cause := range startupEvidenceConcreteFaults {
			reader := faultingWaitHistoryReader{OwnerReader: real, failure: cause}
			err = waitinventory.ObserveCustodians(t.Context(), transactionread.Borrow(tx), reader, j.pin, current, waitinventory.Pending)
			requireEvidenceFault(t, "historical custodian", cause, err)
		}
	})
}

// frameDeadline ends the observation when Err is called the nth time from a
// stack containing every named function, so the deadline lands inside one real
// reader call rather than at an entry check the test controls.
type frameDeadline struct {
	context.Context
	frames []string
	nth    int32
	calls  atomic.Int32
	fired  *atomic.Bool
}

// withFrameDeadline derives a frameDeadline from parent; fired records whether
// the deadline was reached.
func withFrameDeadline(parent context.Context, fired *atomic.Bool, nth int32, frames ...string) context.Context {
	return &frameDeadline{Context: parent, frames: frames, nth: nth, fired: fired}
}

func (c *frameDeadline) Err() error {
	if c.fired.Load() {
		return context.DeadlineExceeded
	}
	if c.onStack() && c.calls.Add(1) == c.nth {
		c.fired.Store(true)
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

func (c *frameDeadline) onStack() bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	seen := make(map[string]bool, len(c.frames))
	for {
		frame, more := frames.Next()
		for _, name := range c.frames {
			if strings.HasSuffix(frame.Function, name) {
				seen[name] = true
			}
		}
		if !more {
			return len(seen) == len(c.frames)
		}
	}
}

// Real readers: the deadline arrives before the control read, after a control
// read that already succeeded, inside the passive store read, and inside the
// transaction reader used by startup settlement.
func TestStartupIntentRealReadersKeepDeadline(t *testing.T) {
	fixture := ownerJournal(t)
	j := fixture.journal
	passive := contextPassiveReader(t, j)
	for _, tc := range []struct {
		name string
		nth  int32
		run  func(context.Context) error
	}{
		{"passive", 1, func(ctx context.Context) error {
			_, _, err := startupread.LatestPinnedIntent(ctx, startupread.Passive(passive), j.pin)
			return err
		}},
		{"transaction before read", 1, transactionLatestIntent(j)},
		{"transaction after read", 2, transactionLatestIntent(j)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fired := new(atomic.Bool)
			err := tc.run(withFrameDeadline(t.Context(), fired, tc.nth, ".LatestPinnedIntent", ".ReadPinnedIntent"))
			if !fired.Load() {
				t.Fatal("deadline never reached the intent read")
			}
			requirePureInterruption(t, tc.name, context.DeadlineExceeded, err)
		})
	}
}

func transactionLatestIntent(j *intentJournal) func(context.Context) error {
	return func(ctx context.Context) error {
		return j.withRecords(ctx, func(_ *taskdir.ControlTransaction, reader transactionread.Reader) error {
			_, _, err := startupread.LatestPinnedIntent(ctx, reader, j.pin)
			return err
		})
	}
}

// sweepFrameDeadline lands a deadline at every context check that a successful
// run makes under the named frames, one run per check. A successful probe run
// counts those checks first, so the sweep provably reaches every one of them.
func sweepFrameDeadline(t *testing.T, frames []string, run func(context.Context) error) {
	t.Helper()
	probe := &frameDeadline{Context: t.Context(), frames: frames, fired: new(atomic.Bool)}
	if err := run(probe); err != nil {
		t.Fatalf("%v probe run failed: %v", frames, err)
	}
	total := probe.calls.Load()
	if total == 0 {
		t.Fatalf("%v: no context check reached the named frames", frames)
	}
	for nth := int32(1); nth <= total; nth++ {
		fired := new(atomic.Bool)
		err := run(withFrameDeadline(t.Context(), fired, nth, frames...))
		if !fired.Load() {
			t.Fatalf("%v check %d of %d was never reached", frames, nth, total)
		}
		requirePureInterruption(t, fmt.Sprintf("%v check %d", frames, nth), context.DeadlineExceeded, err)
	}
}

// Issue #221 follow-up: the runtime-restart route treats an owner-stop wait that
// ended only by its deadline as successor_owner_pending. A deadline inside a
// stop-snapshot or successor intent read must not add evidence or identity.
func TestOwnerStopReadsKeepDeadline(t *testing.T) {
	f := newStopLocatorFixture(t, false)
	pin := f.owner.journal.pin
	snapshot, err := stoprecord.ReadSnapshot(t.Context(), f.reader, pin, 1)
	if err != nil {
		t.Fatal(err)
	}
	sweepFrameDeadline(t, []string{".ReadSnapshot", ".ReadInfrastructureRecordContext"}, func(ctx context.Context) error {
		_, readErr := stoprecord.ReadSnapshot(ctx, f.reader, pin, 1)
		return readErr
	})
	sweepFrameDeadline(t, []string{".VerifySelected", ".ReadInfrastructureRecordContext"}, func(ctx context.Context) error {
		return stoprecord.VerifySelected(ctx, f.reader, snapshot.Locator, snapshot.Names, snapshot.Records)
	})
	putHistoricalFixture(t, f.owner.journal, journalIntent(t, f.owner.journal, 2))
	if accepted, acceptErr := stoprecord.SuccessorAccepted(t.Context(), f.reader, snapshot.Locator); acceptErr != nil || !accepted {
		t.Fatalf("same-boot successor fixture was not accepted: %t %v", accepted, acceptErr)
	}
	// The probe run accepts the successor, so it makes both intent reads and the
	// sweep reaches the readback as well as the first read.
	sweepFrameDeadline(t, []string{".SuccessorAccepted", ".ReadInfrastructureRecordContext"}, func(ctx context.Context) error {
		_, readErr := stoprecord.SuccessorAccepted(ctx, f.reader, snapshot.Locator)
		return readErr
	})
}

type failingContextManifestReader struct {
	contextread.Reader
	err error
}

func (r failingContextManifestReader) Manifest(context.Context, string) (infralaunch.Manifest, error) {
	return infralaunch.Manifest{}, r.err
}

// A concrete launch-context read fault stays an evidence fault even when the
// context also ended; only a pure interruption is reported as interrupted.
func TestReadContextRecordsInterruptionPrecedence(t *testing.T) {
	journal, _ := journalFixture(t)
	reference, _, err := journal.stageContext(t.Context(), contextForJournal(t, journal))
	if err != nil {
		t.Fatal(err)
	}
	journalRecords(t, journal, func(_ *taskdir.ControlTransaction, real transactionread.Reader) {
		for _, cause := range startupEvidenceInterruptions {
			_, readErr := contextread.ReadContextRecords(t.Context(), failingContextManifestReader{real, cause}, reference, journal.pin)
			requirePureInterruption(t, "launch context", cause, readErr)
		}
		for _, cause := range startupEvidenceConcreteFaults {
			_, readErr := contextread.ReadContextRecords(t.Context(), failingContextManifestReader{real, cause}, reference, journal.pin)
			requireEvidenceFault(t, "launch context", cause, readErr)
		}
	})
}
