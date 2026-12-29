package operation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOpenOperationCreatesImmutableRequestOutsideOrdinaryTasks(t *testing.T) {
	store, request, binding := opfixture.New(t)
	wantPrior := taskspec.PriorSession{Provider: request.Provider, ConversationID: "saved-session", PredecessorTaskID: strings.Repeat("b", 32)}
	prior := wantPrior
	request.PriorSession = &prior
	now := time.Date(2026, 9, 15, 12, 0, 0, 123456789, time.FixedZone("test", 7*60*60))
	op, err := OpenOperation(store, request, binding, now)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })

	saved := op.Request()
	identity := struct{ root, task, group, label string }{store.RootID, request.TaskID, contract.GroupForRoot(store.RootID), contract.LabelForIdentity(store.RootID, request.TaskID)}
	gotIdentity := struct{ root, task, group, label string }{saved.RootID, saved.TaskID, saved.Group, saved.Label}
	if gotIdentity != identity {
		t.Fatalf("request identity mismatch: %+v", saved)
	}
	if saved.CreatedAt != now.UTC().Format(time.RFC3339Nano) || saved.Deadline != now.UTC().Add(contract.AdmissionTimeout).Format(time.RFC3339Nano) {
		t.Fatalf("request deadline was not canonical: created=%q deadline=%q", saved.CreatedAt, saved.Deadline)
	}
	if op.Digest() == "" || op.Digest() != contract.RequestDigest(saved) {
		t.Fatalf("request digest mismatch: %q", op.Digest())
	}
	if _, openErr := store.OpenTask(request.TaskID); !errors.Is(openErr, os.ErrNotExist) {
		t.Fatalf("inspection created an ordinary task: %v", openErr)
	}

	control, err := store.OpenInspection(request.TaskID, false)
	opfixture.Must(t, err)
	defer func() { opfixture.Must(t, control.Close()) }()
	var onDisk contract.RequestRecord
	opfixture.Must(t, readControlRecord(control, recordname.Request, &onDisk))
	if !reflect.DeepEqual(onDisk, saved) {
		t.Fatalf("persisted request differs: %+v / %+v", onDisk, saved)
	}
	// Neither the caller's input nor a returned view owns the journal's session.
	request.PriorSession.ConversationID = "mutated-input"
	mutated := op.Request()
	mutated.Task.Provider = "fixture:mutated"
	if mutated.Task.PriorSession == nil {
		t.Fatal("request lost the nested prior session")
	}
	mutated.Task.PriorSession.ConversationID = "mutated-result"
	if got := op.Request(); got.Task.Provider != "fixture:test" || got.Task.PriorSession == nil || *got.Task.PriorSession != wantPrior {
		t.Fatalf("request copy mutation changed journal state: got=%+v saved=%+v", got, saved)
	}
	loaded, err := LoadOperation(store, request.TaskID)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, loaded.Close()) })
	if got := loaded.Request(); got.Task.PriorSession == nil || *got.Task.PriorSession != wantPrior {
		t.Fatalf("request mutation changed persisted session: %+v", got.Task.PriorSession)
	}
}

func TestLoadOperationContextHonorsCanceledCaller(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	opfixture.Must(t, op.Close())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if loaded, loadErr := LoadOperationContext(ctx, store, request.TaskID); loaded != nil || !errors.Is(loadErr, context.Canceled) {
		t.Fatalf("canceled load crossed journal boundary: operation=%v err=%v", loaded, loadErr)
	}
}

func TestOpenOperationContextHonorsCanceledCallerBeforeJournalCreation(t *testing.T) {
	store, request, binding := opfixture.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	operation, err := OpenOperationContext(ctx, store, request, binding, time.Now().UTC())
	if operation != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open returned operation=%v err=%v", operation, err)
	}
	if _, statErr := os.Lstat(filepath.Join(store.Root, "inspections", request.TaskID)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("canceled open created inspection journal: %v", statErr)
	}
}

func TestOpenOperationReplayRetainsOriginalDeadline(t *testing.T) {
	store, request, binding := opfixture.New(t)
	first, err := OpenOperation(store, request, binding, time.Unix(100, 222000000).UTC())
	opfixture.Must(t, err)
	firstRequest := first.Request()
	firstDigest := first.Digest()
	opfixture.Must(t, first.Close())

	second, err := OpenOperation(store, request, binding, time.Unix(1000, 999000000).UTC())
	opfixture.Must(t, err)
	defer func() { opfixture.Must(t, second.Close()) }()
	if second.Request().CreatedAt != firstRequest.CreatedAt || second.Request().Deadline != firstRequest.Deadline || second.Digest() != firstDigest {
		t.Fatalf("replay changed immutable timing or digest: first=%+v second=%+v", firstRequest, second.Request())
	}
}

func TestOpenOperationRejectsSemanticallyEqualNonCanonicalRequest(t *testing.T) {
	store, request, binding := opfixture.New(t)
	first, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	opfixture.Must(t, first.Close())

	path := filepath.Join(store.Root, "inspections", request.TaskID, recordname.Request)
	canonical, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The decoded request remains semantically identical, but this is not the
	// canonical byte representation that the create-once winner published.
	if err = os.WriteFile(path, append([]byte(" \n"), canonical...), 0o600); err != nil {
		t.Fatal(err)
	}
	if replay, replayErr := OpenOperation(store, request, binding, time.Unix(101, 0).UTC()); replay != nil || !errors.Is(replayErr, task.ErrEvidenceFault) {
		t.Fatalf("noncanonical request was accepted: operation=%v err=%v", replay, replayErr)
	}
}

func TestLoadOperationRejectsSemanticallyEqualNonCanonicalRequest(t *testing.T) {
	store, request, binding := opfixture.New(t)
	first, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	opfixture.Must(t, first.Close())

	path := filepath.Join(store.Root, "inspections", request.TaskID, recordname.Request)
	canonical, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(" \n"), canonical...)
	if err = os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if loaded, loadErr := LoadOperation(store, request.TaskID); loaded != nil || !errors.Is(loadErr, task.ErrEvidenceFault) {
		t.Fatalf("noncanonical request was accepted by load: operation=%v err=%v", loaded, loadErr)
	}
	if after, readErr := os.ReadFile(path); readErr != nil || !reflect.DeepEqual(after, tampered) {
		t.Fatalf("failed load modified the stored request: bytes=%q err=%v", after, readErr)
	}
}

func TestOpenOperationExpiredReplayRefusesClaims(t *testing.T) {
	store, request, binding := opfixture.New(t)
	createdAt := time.Unix(100, 0).UTC()
	first, err := OpenOperation(store, request, binding, createdAt)
	opfixture.Must(t, err)
	opfixture.Must(t, first.Close())

	later := createdAt.Add(contract.AdmissionTimeout)
	op, err := OpenOperation(store, request, binding, later)
	opfixture.Must(t, err)
	defer func() { opfixture.Must(t, op.Close()) }()
	if !op.Expired(later) {
		t.Fatal("expired operation reported as live")
	}
	permit, err := op.ClaimSubmission(later)
	if permit != nil || !errors.Is(err, contract.ErrAdmissionExpired) {
		t.Fatalf("expired operation yielded submission authority: permit=%v err=%v", permit, err)
	}
}

func TestInspectionStartClaimDoesNotCrossOperationDeadlineWithBackgroundWhileControlLockHeld(t *testing.T) {
	assertInspectionStartClaimCannotCrossDeadline(t, func(op *Operation, claimAt, _ time.Time) (*StartPermit, error) {
		return op.ClaimStart(claimAt)
	})
}

func TestInspectionStartClaimDoesNotCrossOperationDeadlineWithLaterCallerDeadlineWhileControlLockHeld(t *testing.T) {
	assertInspectionStartClaimCannotCrossDeadline(t, func(op *Operation, claimAt, operationDeadline time.Time) (*StartPermit, error) {
		// Later than the wait below, so stopping only here cannot pass.
		ctx, cancel := context.WithDeadline(context.Background(), operationDeadline.Add(2*hanglimit.Duration))
		defer cancel()
		return op.ClaimStartContext(ctx, claimAt)
	})
}

func assertInspectionStartClaimCannotCrossDeadline(t *testing.T, claim func(*Operation, time.Time, time.Time) (*StartPermit, error)) {
	t.Helper()
	store, request, binding := opfixture.New(t)
	const deadlineWindow = 5 * time.Second
	openedAt := time.Now().UTC().Add(-(contract.AdmissionTimeout - deadlineWindow))
	op, err := OpenOperation(store, request, binding, openedAt)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })

	deadline := op.Deadline()
	if !deadline.After(time.Now()) {
		t.Fatalf("fixture deadline already expired: %s", deadline)
	}
	lockHeld := make(chan struct{})
	releaseLock := make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- op.control.WithLock(context.Background(), func(*taskdir.ControlTransaction) error {
			close(lockHeld)
			<-releaseLock
			return nil
		})
	}()
	<-lockHeld

	claimDone := make(chan struct {
		permit *StartPermit
		err    error
	}, 1)
	go func() {
		permit, claimErr := claim(op, deadline.Add(-time.Millisecond), deadline)
		claimDone <- struct {
			permit *StartPermit
			err    error
		}{permit: permit, err: claimErr}
	}()

	var claimResult struct {
		permit *StartPermit
		err    error
	}
	timer := time.NewTimer(time.Until(deadline) + hanglimit.Duration)
	select {
	case claimResult = <-claimDone:
		timer.Stop()
	case <-timer.C:
		close(releaseLock)
		if err := <-lockDone; err != nil {
			t.Fatal(err)
		}
		t.Fatal("start claim did not stop at the persisted deadline")
	}
	close(releaseLock)
	if err := <-lockDone; err != nil {
		t.Fatal(err)
	}
	if claimResult.permit != nil || !errors.Is(claimResult.err, context.DeadlineExceeded) {
		t.Fatalf("deadline-crossing start claim returned permit=%v err=%v", claimResult.permit, claimResult.err)
	}

	var start contract.StartRecord
	if readErr := readControlRecord(op.control, recordname.Start, &start); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("deadline-crossing claim persisted start record=%+v err=%v", start, readErr)
	}
}

func TestOpenOperationRejectsChangedRequestAndBinding(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	opfixture.Must(t, op.Close())

	changedRequest := request
	changedRequest.RequestedConfig.Model = "changed"
	if _, err = OpenOperation(store, changedRequest, binding, time.Unix(200, 0).UTC()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed request was accepted: %v", err)
	}
	changedBinding := binding
	changedBinding.HelperSHA256 = strings.Repeat("b", 64)
	if _, err = OpenOperation(store, request, changedBinding, time.Unix(200, 0).UTC()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed binding was accepted: %v", err)
	}
}

func TestOpenOperationRejectsInvalidRunnerOwnership(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = "implicit-managed"
	if operation, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC()); operation != nil || err == nil {
		t.Fatalf("invalid runner ownership was accepted: operation=%v err=%v", operation, err)
	}
}

func TestOpenOperationAcceptsGuardianWaitForExplicitRunnerOwnership(t *testing.T) {
	for _, ownership := range []string{taskmeta.RunnerOwnershipManaged, taskmeta.RunnerOwnershipCustom} {
		t.Run(ownership, func(t *testing.T) {
			store, request, binding := opfixture.New(t)
			binding.RunnerOwnership = ownership
			binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
			operation, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
			if err != nil {
				t.Fatal(err)
			}
			opfixture.Must(t, operation.Close())
		})
	}
}

func TestOpenOperationRejectsGuardianWaitWithoutRunnerOwnership(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	if operation, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC()); operation != nil || err == nil {
		t.Fatalf("guardian Wait without runner ownership was accepted: operation=%v err=%v", operation, err)
	}
}

func TestInspectionClaimsHaveOneWinnerAndDistinctPermits(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	defer func() { opfixture.Must(t, op.Close()) }()

	const callers = 8
	type claimResult struct {
		permit *SubmissionPermit
		err    error
	}
	results := make(chan claimResult, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			permit, claimErr := op.ClaimSubmission(time.Unix(101, 0).UTC())
			results <- claimResult{permit: permit, err: claimErr}
		})
	}
	wg.Wait()
	close(results)
	var winner *SubmissionPermit
	winners := 0
	for result := range results {
		if result.permit != nil {
			winner = result.permit
			winners++
			continue
		}
		if result.err == nil || !errors.Is(result.err, task.ErrAlreadySubmitted) {
			t.Fatalf("duplicate submission claim error=%v", result.err)
		}
	}
	if winners != 1 || winner == nil {
		t.Fatalf("submission claims=%d, want one permit", winners)
	}
	if winner.InspectionSubmissionRootID() != request.RootID || winner.InspectionSubmissionTaskID() != request.TaskID || winner.InspectionSubmissionSupervisor() != binding.Supervisor {
		t.Fatalf("submission permit lost immutable request binding: root=%q task=%q supervisor=%+v", winner.InspectionSubmissionRootID(), winner.InspectionSubmissionTaskID(), winner.InspectionSubmissionSupervisor())
	}
	opfixture.Must(t, winner.Consume())
	if !errors.Is(winner.Consume(), task.ErrPermitAlreadyUsed) {
		t.Fatal("submission permit was reusable")
	}

	start, err := op.ClaimStart(time.Unix(102, 0).UTC())
	opfixture.Must(t, err)
	if start == nil {
		t.Fatal("missing distinct start permit")
	}
	opfixture.Must(t, start.Consume())
	if !errors.Is(start.Consume(), task.ErrPermitAlreadyUsed) {
		t.Fatal("start permit was reusable")
	}
}

func TestInspectionClaimReplayRetainsOriginalGuardAtDifferentTime(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	first, err := op.ClaimSubmission(time.Unix(101, 0).UTC())
	opfixture.Must(t, err)
	if first == nil {
		t.Fatal("missing initial submission permit")
	}
	var before contract.SubmissionRecord
	opfixture.Must(t, readControlRecord(op.control, recordname.Submission, &before))
	replay, err := op.ClaimSubmission(time.Unix(102, 0).UTC())
	if replay != nil || !errors.Is(err, task.ErrAlreadySubmitted) {
		t.Fatalf("submission replay at a different time: permit=%v err=%v", replay, err)
	}
	var after contract.SubmissionRecord
	opfixture.Must(t, readControlRecord(op.control, recordname.Submission, &after))
	if before != after {
		t.Fatalf("submission replay changed guard: before=%+v after=%+v", before, after)
	}

	start, err := op.ClaimStart(time.Unix(103, 0).UTC())
	opfixture.Must(t, err)
	if start == nil {
		t.Fatal("missing initial start permit")
	}
	var startBefore contract.StartRecord
	opfixture.Must(t, readControlRecord(op.control, recordname.Start, &startBefore))
	startReplay, err := op.ClaimStart(time.Unix(104, 0).UTC())
	if startReplay != nil || !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("start replay at a different time: permit=%v err=%v", startReplay, err)
	}
	var startAfter contract.StartRecord
	opfixture.Must(t, readControlRecord(op.control, recordname.Start, &startAfter))
	if startBefore != startAfter {
		t.Fatalf("start replay changed guard: before=%+v after=%+v", startBefore, startAfter)
	}
}

func TestInspectionClaimReplayRejectsMalformedDigestAndOutOfRangeGuards(t *testing.T) {
	tests := []struct {
		name   string
		record any
		raw    []byte
	}{
		{name: "malformed", raw: []byte("not-json")},
		{name: "wrong digest", record: contract.SubmissionRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: strings.Repeat("b", 64), CreatedAt: time.Unix(101, 0).UTC().Format(time.RFC3339Nano)}},
		{name: "before operation", record: contract.SubmissionRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: strings.Repeat("a", 64), CreatedAt: time.Unix(99, 0).UTC().Format(time.RFC3339Nano)}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, request, binding := opfixture.New(t)
			op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
			opfixture.Must(t, err)
			t.Cleanup(func() { opfixture.Must(t, op.Close()) })
			path := filepath.Join(store.Root, "inspections", request.TaskID, recordname.Submission)
			if test.raw != nil {
				if writeErr := os.WriteFile(path, test.raw, 0o600); writeErr != nil {
					t.Fatal(writeErr)
				}
			} else {
				if _, putErr := op.control.Put(recordname.Submission, test.record); putErr != nil {
					t.Fatal(putErr)
				}
			}
			permit, err := op.ClaimSubmission(time.Unix(102, 0).UTC())
			if permit != nil || !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("invalid existing guard accepted: permit=%v err=%v", permit, err)
			}
		})
	}
}

func TestInspectionClaimUncertainPublicationYieldsNoPermit(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	defer func() { opfixture.Must(t, op.Close()) }()
	fault := &inspectionPostLinkFault{}
	store.SetFaultInjector(fault)
	permit, err := op.ClaimSubmission(time.Unix(101, 0).UTC())
	if permit != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("uncertain claim yielded authority: permit=%v err=%v", permit, err)
	}
	store.SetFaultInjector(nil)
	permit, err = op.ClaimSubmission(time.Unix(101, 0).UTC())
	if permit != nil || !errors.Is(err, task.ErrAlreadySubmitted) {
		t.Fatalf("uncertain winner was not retained as consumed claim: permit=%v err=%v", permit, err)
	}
}

func TestInspectionClosedOperationYieldsNoAuthority(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
	opfixture.Must(t, err)
	opfixture.Must(t, op.Close())
	permit, err := op.ClaimSubmission(time.Unix(101, 0).UTC())
	if permit != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed operation yielded authority: permit=%v err=%v", permit, err)
	}
	if err = op.Close(); err != nil {
		t.Fatalf("second close failed: %v", err)
	}
}

func TestOpenOperationRejectsMalformedExistingRequestRecords(t *testing.T) {
	cases := map[string][]byte{
		"missing required field": []byte(`{"schema_version":1,"root_id":"11111111111111111111111111111111"}`),
		"unknown field":          []byte(`{"schema_version":1,"root_id":"11111111111111111111111111111111","task_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","unknown":1}`),
		"null root":              []byte(`{"schema_version":1,"root_id":null,"task_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			store, request, binding := opfixture.New(t)
			op, err := OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
			opfixture.Must(t, err)
			opfixture.Must(t, op.Close())
			path := filepath.Join(store.Root, "inspections", request.TaskID, recordname.Request)
			if err = os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if replay, replayErr := OpenOperation(store, request, binding, time.Unix(101, 0).UTC()); replay != nil || replayErr == nil {
				t.Fatalf("malformed request was accepted: operation=%v err=%v", replay, replayErr)
			}
		})
	}
}

type inspectionPostLinkFault struct{ faultfixture.BaseFaultInjector }

func (f *inspectionPostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == recordname.Submission {
		return errors.New("injected inspection post-link failure")
	}
	return nil
}
