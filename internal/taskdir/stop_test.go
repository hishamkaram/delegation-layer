package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestBudgetStopRequiresBoundValidStartGuard(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*startrecord.ProviderStartRecord)
		want   error
	}{
		{"valid", nil, nil},
		{"root", func(r *startrecord.ProviderStartRecord) { r.RootID = strings.Repeat("e", 32) }, taskfault.ErrIdentityMismatch},
		{"task", func(r *startrecord.ProviderStartRecord) { r.TaskID = strings.Repeat("e", 32) }, taskfault.ErrIdentityMismatch},
		{"spec", func(r *startrecord.ProviderStartRecord) { r.SpecSHA256 = strings.Repeat("e", 64) }, taskfault.ErrIdentityMismatch},
		{"meta", func(r *startrecord.ProviderStartRecord) { r.MetaSHA256 = strings.Repeat("e", 64) }, taskfault.ErrIdentityMismatch},
		{"budget", func(r *startrecord.ProviderStartRecord) { r.BudgetNanos++ }, taskfault.ErrIdentityMismatch},
		{"schema", func(r *startrecord.ProviderStartRecord) { r.SchemaVersion++ }, taskfault.ErrUnsupportedSchema},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			submitfixture.Submit[*SubmissionPermit](t, td)
			submitfixture.Receipt(t, td)
			runner := executionfixture.Consume(t, td.PrepareStart)
			guard, err := runner.Record()
			testassert.Must(t, err)
			testassert.Must(t, runner.Release())
			mutateStartGuardForTest(t, td, guard, tc.mutate)
			permit, err := td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
			if permit != nil {
				testassert.Must(t, permit.Release())
			}
			if tc.want == nil {
				testassert.Must(t, err)
				if permit == nil {
					t.Fatal("valid bound start did not grant budget request")
				}
				return
			}
			if permit != nil || !errors.Is(err, tc.want) {
				t.Fatalf("invalid start guard granted stop authority: permit=%v error=%v", permit != nil, err)
			}
			if _, err := td.ReadStopRequest("budget"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid guard persisted budget request: %v", err)
			}
		})
	}
}

func mutateStartGuardForTest(t *testing.T, td *TaskDir, guard *startrecord.ProviderStartRecord, mutate func(*startrecord.ProviderStartRecord)) {
	t.Helper()
	if mutate == nil {
		return
	}
	mutate(guard)
	data, err := controlrecord.MarshalCanonical(guard)
	testassert.Must(t, err)
	testfiles.Write(t, filepath.Join(td.Dir, "provider.start"), data)
}

func TestStopPermitDoesNotInterfereWithRunner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	runner := executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	fresh, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, fresh.Close()) }()
	id := strings.Repeat("c", 32)
	permit, err := fresh.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	copied := *permit
	request, err := permit.Request()
	testassert.Must(t, err)
	request.TaskID = "changed"
	if request.NumericTaskID == nil {
		t.Fatal("saved supervisor target missing from stop request")
	}
	*request.NumericTaskID = 99
	original, err := copied.Request()
	testassert.Must(t, err)
	if original.TaskID != td.TaskID || original.NumericTaskID == nil || *original.NumericTaskID != 7 {
		t.Fatal("mutable stop request")
	}
	testassert.Must(t, permit.Consume())
	if err = copied.Consume(); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatal(err)
	}
	if p, retryErr := fresh.PrepareStop(id, "user", time.Time{}); p != nil || !errors.Is(retryErr, task.ErrStopAlreadyRequested) {
		t.Fatalf("duplicate stop authority: %v %v", p, retryErr)
	}
	testassert.Must(t, permit.Release())
	if err = copied.Consume(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	testassert.Must(t, writer.Close())
	testassert.Must(t, runner.Release())
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.exit"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

func TestStopTargetSnapshotRejectsChangedReceipt(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("f", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	request, err := permit.Request()
	testassert.Must(t, err)
	if request.NumericTaskID == nil || *request.NumericTaskID != 7 {
		t.Fatalf("unexpected target snapshot: %+v", request.NumericTaskID)
	}
	testassert.Must(t, permit.Release())

	changed := submitfixture.Receipt(t, td)
	changed.NumericTaskID = 8
	data, err := controlrecord.MarshalCanonical(changed)
	testassert.Must(t, err)
	testfiles.Write(t, filepath.Join(td.Dir, "supervisor.ref.json"), data)
	if _, err = td.ReadStopRequest(id); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed receipt target accepted: %v", err)
	}
	if err = td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: 8, Action: "kill", Acknowledged: true}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed receipt target reached reply: %v", err)
	}
}

func TestNilStopTargetIsNeverUpgradedByLaterReceipt(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	id := strings.Repeat("a", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	request, err := permit.Request()
	testassert.Must(t, err)
	if request.NumericTaskID != nil {
		t.Fatalf("unexpected target snapshot: %v", *request.NumericTaskID)
	}
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())

	submitfixture.Receipt(t, td)
	if err = td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("nil snapshot upgraded by later receipt: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".reply.json"))

	newID := strings.Repeat("b", 32)
	newPermit, err := td.PrepareStop(newID, "user", time.Time{})
	testassert.Must(t, err)
	newRequest, err := newPermit.Request()
	testassert.Must(t, err)
	if newRequest.NumericTaskID == nil || *newRequest.NumericTaskID != 7 {
		t.Fatalf("new request did not snapshot later receipt: %+v", newRequest.NumericTaskID)
	}
	testassert.Must(t, newPermit.Release())
}

func TestStopDurabilityFailureNeverGrantsAuthority(t *testing.T) {
	for _, fault := range []string{"write", "short-write", "file-barrier", "close", "link", "post-link", "after-barrier", "cleanup-destination"} {
		t.Run(fault, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
			submitfixture.Submit[*SubmissionPermit](t, td)
			id := strings.Repeat("c", 32)
			s.SetFaultInjector(stagefixture.Track(id+".request.json", fault))
			permit, err := td.PrepareStop(id, "user", time.Time{})
			if permit != nil || err == nil {
				t.Fatalf("fault granted authority: %v %v", permit, err)
			}
			s.SetFaultInjector(nil)
			if fault == "post-link" || fault == "after-barrier" || fault == "cleanup-destination" {
				permit, err = td.PrepareStop(id, "user", time.Time{})
				if permit != nil || !errors.Is(err, task.ErrStopAlreadyRequested) {
					t.Fatalf("uncertain request replayed: %v %v", permit, err)
				}
			} else {
				testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".request.json"))
			}
		})
	}
}

func TestStopReceiptsRemainDistinctAndBound(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("d", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	facts := stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: "accepted"}
	bad := facts
	bad.NumericTaskID = 8
	if err = td.RecordStopReplyContext(t.Context(), id, bad); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), id, facts))
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), id, facts))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".observed.json"))
	if err = td.RecordStopObservationContext(t.Context(), id, stoprecord.StopObservationFacts{NumericTaskID: 7, State: "running"}); err == nil {
		t.Fatal("nonterminal observation froze receipt")
	}
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), id, stoprecord.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}))
	observation, err := td.ReadStopObservation(id)
	testassert.Must(t, err)
	if !observation.Terminated {
		t.Fatal("end observation missing")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.exit"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

func TestContextStopRecordsRejectCanceledBeforeStaging(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("7", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	facts := stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: "accepted"}
	if err = td.RecordStopReplyContext(ctx, id, facts); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop reply was staged: %v", err)
	}
	if err = td.RecordStopObservationContext(ctx, id, stoprecord.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop observation was staged: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".reply.json"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".observed.json"))
}

func TestContextStopRecordsReplayAndConflictPreserveBytes(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("8", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	ctx := context.Background()
	facts := stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: "accepted"}
	testassert.Must(t, td.RecordStopReplyContext(ctx, id, facts))
	replyBytes := testfiles.Read(t, filepath.Join(td.Dir, "stop", id+".reply.json"))
	testassert.Must(t, td.RecordStopReplyContext(ctx, id, facts))
	if !bytes.Equal(replyBytes, testfiles.Read(t, filepath.Join(td.Dir, "stop", id+".reply.json"))) {
		t.Fatal("identical stop reply replay replaced authoritative bytes")
	}
	conflict := facts
	conflict.Acknowledged = false
	if err = td.RecordStopReplyContext(ctx, id, conflict); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting stop reply was accepted: %v", err)
	}
	if !bytes.Equal(replyBytes, testfiles.Read(t, filepath.Join(td.Dir, "stop", id+".reply.json"))) {
		t.Fatal("conflicting stop reply mutated authoritative bytes")
	}

	observationFacts := stoprecord.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}
	testassert.Must(t, td.RecordStopObservationContext(ctx, id, observationFacts))
	observationPath := filepath.Join(td.Dir, "stop", id+".observed.json")
	observationBytes := testfiles.Read(t, observationPath)
	testassert.Must(t, td.RecordStopObservationContext(ctx, id, observationFacts))
	if !bytes.Equal(observationBytes, testfiles.Read(t, observationPath)) {
		t.Fatal("identical stop observation replay replaced authoritative bytes")
	}
}

func TestReadStopRecordsPreservesUnknownOptionalFacts(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	firstID, secondID := strings.Repeat("1", 32), strings.Repeat("2", 32)
	firstPermit, err := td.PrepareStop(firstID, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, firstPermit.Release())
	secondPermit, err := td.PrepareStop(secondID, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, secondPermit.Release())
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), firstID, stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: "accepted"}))
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), firstID, stoprecord.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}))

	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if len(rows) != 2 || rows[0].Request.RequestID != firstID || rows[1].Request.RequestID != secondID {
		t.Fatalf("stop records not sorted or complete: %+v", rows)
	}
	if rows[0].Reply == nil || rows[0].Observation == nil || rows[1].Reply != nil || rows[1].Observation != nil {
		t.Fatalf("optional stop facts changed: %+v", rows)
	}
	rows[0].Request.TaskID = "changed"
	again, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if again[0].Request.TaskID != td.TaskID {
		t.Fatal("stop record read escaped mutable storage")
	}

	testfiles.Write(t, filepath.Join(td.Dir, "stop", secondID+".reply.json"), []byte("malformed"))
	if _, err = td.ReadStopRecords(); err == nil {
		t.Fatal("malformed reply was treated as absent")
	}
}

func TestReadStopRecordsRejectsOrphanedSideRecord(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.store.mkdir(filepath.Join(td.Dir, "stop"), nil))
	testfiles.Write(t, filepath.Join(td.Dir, "stop", "orphan.reply.json"), []byte("{}"))
	if _, err := td.ReadStopRecords(); err == nil {
		t.Fatal("orphaned reply was treated as absent")
	}
}

func TestReadStopRecordsWithoutStopDirectoryIsEmpty(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if rows == nil || len(rows) != 0 {
		t.Fatalf("unexpected records: %+v", rows)
	}
}

func TestStopInspectionRecognizesOnlyDurableStageNames(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	stopDir := filepath.Join(td.Dir, "stop")
	testassert.Must(t, td.store.mkdir(stopDir, nil))
	validStage := filepath.Join(stopDir, "stage."+strings.Repeat("a", 32)+".tmp")
	testfiles.Write(t, validStage, []byte("partial"))
	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if len(rows) != 0 {
		t.Fatalf("staged stop record became durable: %+v", rows)
	}
	testfiles.Write(t, filepath.Join(stopDir, "stage.not-a-real-id.tmp"), []byte("partial"))
	if _, err = td.ReadStopRecords(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("malformed stage name was ignored: %v", err)
	}
}

func TestStopReplyControlLimitAndBoundaryRetry(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("3", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	tooLarge := stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: strings.Repeat("\"", controlrecord.MaxControlRecordSize)}
	if err = td.RecordStopReplyContext(t.Context(), id, tooLarge); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized stop reply accepted: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".reply.json"))

	request, digest, receipt, err := td.stopEvidence(id)
	testassert.Must(t, err)
	ref := request.Supervisor
	base := stoprecord.StopReplyRecord{SchemaVersion: task.SchemaVersion, RootID: request.RootID, TaskID: request.TaskID, SpecSHA256: request.SpecSHA256, MetaSHA256: request.MetaSHA256, Label: request.Label, Supervisor: &ref, RequestID: id, RequestSHA256: digest, NumericTaskID: &receipt.NumericTaskID, Action: "kill", Acknowledged: true, RepliedAt: "2026-09-14T00:00:00.123456789Z"}
	message := controlfixture.ExactEscapedValue(t, func(value string) any {
		candidate := base
		candidate.Message = value
		return candidate
	})
	facts := stoprecord.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true, Message: message}
	base.Message = message
	data, err := controlrecord.MarshalCanonical(base)
	testassert.Must(t, err)
	_, cleanup, err := td.store.stageAndCommit(filepath.Join(td.Dir, "stop"), id+".reply.json", data, nil)
	testassert.Must(t, errors.Join(err, cleanup))
	original := testfiles.Read(t, filepath.Join(td.Dir, "stop", id+".reply.json"))
	if len(original) != controlrecord.MaxControlRecordSize {
		t.Fatalf("stop reply boundary size changed: %d", len(original))
	}
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), id, facts))
	if !bytes.Equal(original, testfiles.Read(t, filepath.Join(td.Dir, "stop", id+".reply.json"))) {
		t.Fatal("boundary stop reply retry replaced bytes")
	}
}

func TestBudgetRequestIdentityAndDeadline(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	if p, err := td.PrepareStop("budget", "budget", time.Now()); p != nil || err == nil {
		t.Fatal("queued budget request accepted")
	}
	runner := executionfixture.Consume(t, td.PrepareStart)
	defer func() { testassert.Must(t, runner.Release()) }()
	if p, err := td.PrepareStop("budget", "budget", time.Time{}); p != nil || err == nil {
		t.Fatal("missing deadline accepted")
	}
	deadline := time.Now().Add(time.Minute)
	p, err := td.PrepareStop("budget", "budget", deadline)
	testassert.Must(t, err)
	request, err := p.Request()
	testassert.Must(t, err)
	if request.Deadline != deadline.UTC().Format(time.RFC3339Nano) || request.BudgetNanos != int64(time.Minute) {
		t.Fatal("budget evidence changed")
	}
	testassert.Must(t, p.Release())
	if err = p.Consume(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
}

func TestStopTerminalNoopAndLateReceiptRead(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	runner := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, runner.Release())
	executionfixture.Collect(t, td.Collect)
	if p, err := td.PrepareStop(strings.Repeat("e", 32), "user", time.Time{}); p != nil || !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("terminal stop authority: %v %v", p, err)
	}
	if err := os.RemoveAll(filepath.Join(td.Dir, "stop")); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareStopContextCanceledCallerCannotPublishOrConsumeRequest(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("9", 32)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	permit, err := td.PrepareStopContext(ctx, id, "user", time.Time{})
	if permit != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller gained stop authority: permit=%v err=%v", permit, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".request.json"))
	permit, err = td.PrepareStopContext(t.Context(), id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	request, err := td.ReadStopRequest(id)
	testassert.Must(t, err)
	if request.RequestID != id || request.Cause != "user" {
		t.Fatalf("uncanceled caller lost canonical request: %+v", request)
	}
}

type stopStageCounter struct {
	faultfixture.BaseFaultInjector
	writes int
}

func (f *stopStageCounter) OnStageWrite(_ string, data []byte) (int, error) {
	f.writes++
	return len(data), nil
}

func TestMissingStopReceiptNeverMeansRequestAbsent(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("b", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	receipt := filepath.Join(td.Dir, "supervisor.ref.json")
	original := testfiles.Read(t, receipt)
	testassert.Must(t, os.Remove(receipt))
	if _, err = td.ReadStopRequest(id); task.RecordAbsent(err) || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, task.ErrEvidenceFault) {
		t.Errorf("visible request with missing receipt = %v, classified absent = %v", err, task.RecordAbsent(err))
	}
	probe := &stopStageCounter{}
	td.store.SetFaultInjector(probe)
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	permit, err = td.PrepareStop(id, "user", time.Time{})
	if permit != nil || probe.writes != 0 || task.RecordAbsent(err) || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing receipt: permit release = %v, writes = %d, error = %v", permit.Release(), probe.writes, err)
	}
	checkStopReaders(t, td, filepath.Join(td.Dir, "stop"), task.ErrEvidenceFault)
	td.store.SetFaultInjector(probe)
	testfiles.Write(t, receipt, original)
	permit, err = td.PrepareStop(id, "user", time.Time{})
	if permit != nil || probe.writes != 0 || !errors.Is(err, task.ErrStopAlreadyRequested) {
		t.Fatalf("restored receipt: permit release = %v, writes = %d, error = %v", permit.Release(), probe.writes, err)
	}
}

func TestStopReplyComparisonProvesBothDirectories(t *testing.T) {
	td, id, receipt := stopObservationFixture(t, storefixture.Open(t, InitStore))
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: receipt.NumericTaskID, Action: "kill", Acknowledged: true}))
	reply, err := td.ReadStopReply(id)
	testassert.Must(t, err)
	(*reply.NumericTaskID)++
	testassert.Must(t, stoprecord.ValidateStopReplyRecord(reply))
	data, err := controlrecord.MarshalCanonical(reply)
	testassert.Must(t, err)
	stop := filepath.Join(td.Dir, "stop")
	testfiles.Write(t, filepath.Join(stop, id+stopinventory.ReplySuffix), data)
	checkStopProofPath(t, td, []string{stop, td.Dir}, taskfault.ErrIdentityMismatch, func() error {
		rows, readErr := td.ReadDurableStopRecordsContext(t.Context())
		if len(rows) != 0 {
			t.Fatal("returned a mismatched reply")
		}
		return readErr
	})
}

func TestStopRequestMissingPreparedDependencyIsEvidenceFailure(t *testing.T) {
	td, id, receipt := stopObservationFixture(t, storefixture.Open(t, InitStore))
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	if _, err := td.ReadStopRequest(id); task.RecordAbsent(err) || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, task.ErrEvidenceFault) {
		t.Errorf("visible stop request with missing metadata = %v, classified absent = %v", err, task.RecordAbsent(err))
	}
	checkStopRefusal(t, td, filepath.Join(td.Dir, "stop"), task.ErrEvidenceFault, func() error {
		return td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: receipt.NumericTaskID, Action: "kill", Acknowledged: true})
	})
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+stopinventory.ReplySuffix))
}

func TestStopComparisonProvesOnlyTheRecordsUsed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mutate     func(*stoprecord.StopRequestRecord)
		taskRecord bool
	}{
		{"wrong request ID", func(r *stoprecord.StopRequestRecord) { r.RequestID = strings.Repeat("d", 32) }, false},
		{"budget", func(r *stoprecord.StopRequestRecord) { r.BudgetNanos++ }, true},
		{"prepared digest", func(r *stoprecord.StopRequestRecord) { r.SpecSHA256 = taskdigest.ComputeSHA256([]byte("other")) }, true},
		{"numeric receipt", func(r *stoprecord.StopRequestRecord) { *r.NumericTaskID++ }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			submitfixture.Submit[*SubmissionPermit](t, td)
			submitfixture.Receipt(t, td)
			id := strings.Repeat("b", 32)
			permit, err := td.PrepareStop(id, "user", time.Time{})
			testassert.Must(t, err)
			request, err := permit.Request()
			testassert.Must(t, errors.Join(err, permit.Release()))
			tc.mutate(request)
			testassert.Must(t, stoprecord.ValidateStopRequestRecord(request))
			data, err := controlrecord.MarshalCanonical(request)
			testassert.Must(t, err)
			stop := filepath.Join(td.Dir, "stop")
			testfiles.Write(t, filepath.Join(stop, id+stopinventory.RequestSuffix), data)
			probe := &prooffixture.EveryProofFault{}
			td.store.SetFaultInjector(probe)
			_, err = td.ReadStopRecords()
			td.store.SetFaultInjector(nil)
			if !errors.Is(err, taskfault.ErrIdentityMismatch) || len(probe.Proofs()) != 0 {
				t.Fatalf("passive mismatch = %v, proofs = %v", err, probe.Proofs())
			}
			dirs := []string{stop}
			if tc.taskRecord {
				dirs = append(dirs, td.Dir)
			}
			checkStopProofPath(t, td, dirs, taskfault.ErrIdentityMismatch, func() error {
				requested, readErr := td.ProveUserStopRequestedContext(t.Context())
				if requested {
					t.Fatal("acted on a mismatched stop")
				}
				return readErr
			})
		})
	}
}

func TestStopReaderProvesTheMalformedDependencyDirectory(t *testing.T) {
	td, id, receipt := stopObservationFixture(t, storefixture.Open(t, InitStore))
	testfiles.Write(t, filepath.Join(td.Dir, "supervisor.ref.json"), []byte(`{"k":1,"k":2}`))
	checkStopReaders(t, td, td.Dir, controlrecord.ErrDuplicateKey)
	checkStopRefusal(t, td, td.Dir, controlrecord.ErrDuplicateKey, func() error {
		return td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: receipt.NumericTaskID, Action: "kill", Acknowledged: true})
	})
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+stopinventory.ReplySuffix))
}

func TestMalformedStopRequestRefusesReply(t *testing.T) {
	td, id, receipt := stopObservationFixture(t, storefixture.Open(t, InitStore))
	dir := filepath.Join(td.Dir, "stop")
	testfiles.Write(t, filepath.Join(dir, id+stopinventory.RequestSuffix), []byte(`{"k":1,"k":2}`))
	checkStopRefusal(t, td, dir, controlrecord.ErrDuplicateKey, func() error {
		return td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: receipt.NumericTaskID, Action: "kill", Acknowledged: true})
	})
	testfiles.RequireAbsent(t, filepath.Join(dir, id+stopinventory.ReplySuffix))
}

func TestStopReadProofOnlyCoversARecordBeingUsed(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	probe := &prooffixture.DirectoryTrace{}
	td.store.SetFaultInjector(probe)
	t.Cleanup(func() { td.store.SetFaultInjector(nil) })
	records, err := td.ReadDurableStopRecordsContext(t.Context())
	if err != nil || len(records) != 0 || len(probe.Dirs) != 0 {
		t.Fatalf("absent stops = %v, %v, proofs = %v", records, err, probe.Dirs)
	}
	if requested, readErr := td.ProveUserStopRequestedContext(t.Context()); readErr != nil || requested || len(probe.Dirs) != 0 {
		t.Fatalf("absent user stop = %v, %v, proofs = %v", requested, readErr, probe.Dirs)
	}
	if err = td.RequireTaskLaunchPermissionContext(t.Context()); err != nil || len(probe.Dirs) != 0 {
		t.Fatalf("unfenced launch = %v, proofs = %v", err, probe.Dirs)
	}
	td.store.SetFaultInjector(nil)
	id := strings.Repeat("c", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	td.store.SetFaultInjector(probe)
	records, err = td.ReadDurableStopRecordsContext(t.Context())
	if err != nil || len(records) != 1 || records[0].Request.RequestID != id || len(probe.Dirs) != 1 || probe.Dirs[0] != filepath.Join(td.Dir, "stop") {
		t.Fatalf("durable user stop = %v, %v, proofs = %v", records, err, probe.Dirs)
	}
}

func TestStopRefusalKeepsNativeReadFault(t *testing.T) {
	for _, stop := range []bool{false, true} {
		fixtureStore := storefixture.Open(t, InitStore)
		td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
		id := strings.Repeat("b", 32)
		path := malformedRefusalRecord(t, td, id, stop, controlrecord.ErrDuplicateKey)
		testassert.Must(t, os.Chmod(path, 0))
		t.Cleanup(func() { testassert.Must(t, os.Chmod(path, 0o600)) })
		probe := &prooffixture.EveryProofFault{}
		td.store.SetFaultInjector(probe)
		permit, stopErr := td.PrepareStop(id, "user", time.Time{})
		refused, launchErr := td.TaskLaunchRefusedContext(t.Context())
		td.store.SetFaultInjector(nil)
		if permit != nil || refused || len(probe.Proofs()) != 0 {
			t.Fatalf("unreadable %s: permit release = %v, refused = %v, proofs = %v", path, permit.Release(), refused, probe.Proofs())
		}
		for _, err := range []error{stopErr, launchErr} {
			if !errors.Is(err, os.ErrPermission) || errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrInvariantFault) {
				t.Fatalf("unreadable %s: %v, want native read fault", path, err)
			}
		}
	}
}

// stopRequestProofFault refuses the proof of one stop request while armed.
type stopRequestProofFault struct {
	faultfixture.BaseFaultInjector
	request string
	armed   bool
	refused int
}

func (f *stopRequestProofFault) OnPostLinkDirBarrier(path string) error {
	if !f.armed || path != f.request {
		return nil
	}
	f.refused++
	return errors.New("injected stop request barrier failure")
}

// A stop request with a different deadline than its recorded winner is a
// conflict only once the winner is proven: beside a failed proof it is
// uncertainty with no conflict and no permit.
func TestDifferentStopRequestIsAConflictOnlyOverAProvenWinner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
	deadline := time.Now().Add(time.Minute)
	permit, err := td.PrepareStop("budget", "budget", deadline)
	testassert.Must(t, err)
	testassert.Must(t, errors.Join(permit.Consume(), permit.Release()))

	fault := &stopRequestProofFault{request: filepath.Join(td.Dir, "stop", "budget.request.json"), armed: true}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	later := deadline.Add(time.Minute)
	permit, err = td.PrepareStop("budget", "budget", later)
	if permit != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) || fault.refused != 1 {
		t.Fatalf("different stop request over an unproven winner = %v, %v after %d refused proofs; want uncertainty without conflict", permit, err, fault.refused)
	}
	fault.armed = false
	if permit, err = td.PrepareStop("budget", "budget", later); permit != nil || !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("different stop request over a proven winner = %v, %v; want conflict", permit, err)
	}
	if permit, err = td.PrepareStop("budget", "budget", deadline); permit != nil || !errors.Is(err, task.ErrStopAlreadyRequested) {
		t.Fatalf("identical stop request = %v, %v; want already requested", permit, err)
	}
}

// stopObservationFixture is a submitted, started and closed task with one
// budget stop request that owes its reply and observation.
func stopObservationFixture(t *testing.T, s *Store) (*TaskDir, string, supervisorreceipt.SupervisorReceipt) {
	t.Helper()
	td := handoffTask(t, s)
	submitfixture.Submit[*SubmissionPermit](t, td)
	receipt := submitfixture.Receipt(t, td)
	testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
	id := "budget"
	permit, err := td.PrepareStop(id, "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	return td, id, receipt
}

// A stop reply and a stop observation name their request, and a stop
// directory holding either without that request is rejected for good. Their
// writers therefore prove the request before linking anything: with that
// proof failing they link nothing, and a retry publishes.
func TestStopReplyAndObservationProveTheRequestTheyName(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td, id, receipt := stopObservationFixture(t, s)
	stop := filepath.Join(td.Dir, "stop")
	reply := stoprecord.StopReplyFacts{NumericTaskID: receipt.NumericTaskID, Action: "kill", Acknowledged: true}

	s.SetFaultInjector(prooffixture.FailRecords(stop))
	err := td.RecordStopReplyContext(t.Context(), id, reply)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("reply over an unproven request = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(stop, id+".reply.json"))
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), id, reply))

	closeObservedLifetime(t, td)
	observed := stoprecord.StopObservationFacts{NumericTaskID: receipt.NumericTaskID, Terminated: true, State: "ended"}
	s.SetFaultInjector(prooffixture.FailRecords(stop))
	err = td.RecordStopObservationContext(t.Context(), id, observed)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("observation over an unproven request = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(stop, id+".observed.json"))
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), id, observed))
	if _, err = td.ReadStopObservation(id); err != nil {
		t.Fatalf("observation after the proof succeeded: %v", err)
	}
}

// A stop request that already exists is reported as already requested only
// after its directory barrier is repeated.
func TestStopRequestExistingWinnerIsAcknowledged(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	id := strings.Repeat("e", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())

	s.SetFaultInjector(prooffixture.FailWinner(id + ".request.json"))
	if retry, retryErr := td.PrepareStop(id, "user", time.Time{}); retry != nil || !errors.Is(retryErr, prooferr.ErrUncertainDurability) || errors.Is(retryErr, task.ErrStopAlreadyRequested) {
		t.Fatalf("stop retry over an unacknowledged winner = %v, %v; want uncertain durability", retry, retryErr)
	}
	s.SetFaultInjector(nil)
	if retry, retryErr := td.PrepareStop(id, "user", time.Time{}); retry != nil || !errors.Is(retryErr, task.ErrStopAlreadyRequested) {
		t.Fatalf("acknowledged stop retry = %v, %v; want already requested", retry, retryErr)
	}
}

// The lifetime owner terminates on a user stop only after proving the
// request durable. An observer reads the same request without a barrier, and
// a task with no request costs the owner none either.
func TestLifetimeOwnerProvesUserStopBeforeActing(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	stopDirectory := filepath.Join(td.Dir, "stop")

	observed := prooffixture.FailTaskDirectory(stopDirectory)
	s.SetFaultInjector(observed)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	if requested, err := td.ProveUserStopRequestedContext(t.Context()); requested || err != nil || len(observed.Barriers()) != 0 {
		t.Fatalf("no user stop = %v, %v with barriers %v; want no request and no barrier", requested, err, observed.Barriers())
	}

	s.SetFaultInjector(nil)
	permit, err := td.PrepareStop(strings.Repeat("e", 32), "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	observed = prooffixture.FailTaskDirectory(stopDirectory)
	s.SetFaultInjector(observed)
	if requested, err := td.UserStopRequestedContext(t.Context()); !requested || err != nil || len(observed.Barriers()) != 0 {
		t.Fatalf("observed user stop = %v, %v with barriers %v; want the request and no barrier", requested, err, observed.Barriers())
	}
	if requested, err := td.ProveUserStopRequestedContext(t.Context()); requested || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("owner view of an unproven user stop = %v, %v; want uncertain durability", requested, err)
	}
	observed.Recover()
	if requested, err := td.ProveUserStopRequestedContext(t.Context()); !requested || err != nil {
		t.Fatalf("owner view of a durable user stop = %v, %v; want the request", requested, err)
	}
}

// The owner records a terminated stop observation, a later handoff witness,
// only on a closure proven durable; with the closure's barrier failing it
// records nothing.
func TestStopObservationProvesTheClosureItRecords(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	submitfixture.Submit[*SubmissionPermit](t, td)
	receipt := submitfixture.Receipt(t, td)
	testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
	id := "budget"
	permit, err := td.PrepareStop(id, "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), id, stoprecord.StopReplyFacts{NumericTaskID: receipt.NumericTaskID, Action: "kill", Acknowledged: true}))
	closeObservedLifetime(t, td)
	facts := stoprecord.StopObservationFacts{NumericTaskID: receipt.NumericTaskID, Terminated: true, State: "ended"}

	// Reacquiring the existing owner lease issues no barrier, so the first
	// barrier of the lifetime directory is the proof of the closure read.
	s.SetFaultInjector(prooffixture.FailAfter(filepath.Join(td.Dir, "lifetime"), 0))
	err = td.RecordStopObservationContext(t.Context(), id, facts)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("observation over an unproven closure = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+".observed.json"))
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), id, facts))
}

// closeObservedLifetime records a complete closed lifetime for td.
func closeObservedLifetime(t *testing.T, td *TaskDir) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	deadline := time.Now().UTC().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "observed-plan", BootID: "observed-boot", Deadline: deadline})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "observed-scope", BootID: "observed-boot", Deadline: deadline})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "observed-start", BootID: "observed-boot"})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationRequested)
	testassert.Must(t, err)
	_, err = td.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceExactWorker, "observed-boot")
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
}
