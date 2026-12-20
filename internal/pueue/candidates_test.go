package pueue

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/cleanup"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// candidateFaultRecorder records which candidates each application callback
// and the queue removal saw during one pass.
type candidateFaultRecorder struct {
	mu         sync.Mutex
	prepared   [][]int64
	custody    [][]int64
	authorized [][]int64
	removed    []string
}

func jobIDs(jobs []queuestatus.Job) []int64 {
	ids := make([]int64, 0, len(jobs))
	for _, job := range jobs {
		ids = append(ids, job.ID)
	}
	return ids
}

// reportedCandidateIDs returns the sorted job IDs of the candidate faults
// joined into err.
func reportedCandidateIDs(err error) []int64 {
	var ids []int64
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			ids = append(ids, reportedCandidateIDs(cause)...)
		}
		slices.Sort(ids)
		return ids
	}
	var fault *cleanup.CandidateError
	if errors.As(err, &fault) {
		ids = append(ids, fault.JobID)
	}
	return ids
}

func uncertainCandidate(id int64) error {
	return &cleanup.CandidateError{JobID: id, Err: fmt.Errorf("%w: injected candidate proof", prooferr.ErrUncertainDurability)}
}

// A candidate whose evidence could not be proven durable takes no further
// effect in the pass, even when a later recapture would prove it: preparation
// and authorization faults exclude it from custody, authorization, settling
// re-preparation and removal, while unrelated candidates
// are still removed. The pass then reports the uncertainty instead of ending
// clean.
func TestMaintenancePassExcludesAnUnprovenCandidateAndReportsIt(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	writeLargePrivateQueue(t, fixture.StateRoot, true)
	var record candidateFaultRecorder
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "remove") {
			record.mu.Lock()
			record.removed = append(record.removed, event.Argv[len(event.Argv)-1])
			record.mu.Unlock()
		}
	}
	client.options.PrivateTerminalEvidencePreparer = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		record.mu.Lock()
		defer record.mu.Unlock()
		record.prepared = append(record.prepared, jobIDs(jobs))
		if len(record.prepared) == 1 {
			return errors.Join(uncertainCandidate(0), nil)
		}
		return nil
	}
	client.options.PrivateTerminalCustodyReleaser = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, scope PrivateTerminalCustodyScope) error {
		record.mu.Lock()
		defer record.mu.Unlock()
		record.custody = append(record.custody, jobIDs(scope.Candidates))
		return nil
	}
	client.options.SuccessfulCleanupAuthorizer = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		record.mu.Lock()
		defer record.mu.Unlock()
		record.authorized = append(record.authorized, jobIDs(jobs))
		if len(record.authorized) == 1 {
			// Candidate 1 fails its proof; the plan still settles and names
			// the failed candidates, which the pass must not act on.
			return PrivateQueueCleanupPlan{RemoveIDs: []int64{0, 1}, Settling: true}, errors.Join(errors.Join(uncertainCandidate(1)))
		}
		return PrivateQueueCleanupPlan{RemoveIDs: []int64{0, 1, 2}}, nil
	}
	run := newPrivateQueueMaintenanceRun(client, false)
	var capture privateCleanupCapture
	err := run.withBegunGeneration(t.Context(), func(lockedContext context.Context) error {
		var captureErr error
		capture, captureErr = run.worker.capturePrivateCleanup(lockedContext, false)
		return captureErr
	})
	if err == nil {
		err = run.cleanCapturedGeneration(t.Context(), capture, false)
	}
	if faults := reportedCandidateIDs(err); !errors.Is(err, prooferr.ErrUncertainDurability) || !slices.Equal(faults, []int64{0, 1}) {
		t.Fatalf("pass over unproven candidates = %v reporting %v, want the uncertainty of candidates 0 and 1", err, faults)
	}
	record.assertExcluded(t)
}

// assertExcluded checks that candidates 0 and 1 took no effect after their
// proofs failed while unrelated row 2 was still removed.
func (record *candidateFaultRecorder) assertExcluded(t *testing.T) {
	t.Helper()
	if len(record.prepared) != 2 || slices.Contains(record.prepared[1], 0) || slices.Contains(record.prepared[1], 1) {
		t.Fatalf("settling recapture prepared %v, want neither unproven candidate", record.prepared)
	}
	if len(record.custody) != 2 || slices.Contains(record.custody[0], 0) || slices.Contains(record.custody[1], 0) || slices.Contains(record.custody[1], 1) {
		t.Fatalf("custody released %v, want no unproven candidate after it failed", record.custody)
	}
	if len(record.authorized) != 2 || slices.Contains(record.authorized[0], 0) || slices.Contains(record.authorized[1], 0) || slices.Contains(record.authorized[1], 1) {
		t.Fatalf("authorization saw %v, want no unproven candidate after it failed", record.authorized)
	}
	if slices.Contains(record.removed, strconv.Itoa(0)) || slices.Contains(record.removed, strconv.Itoa(1)) || !slices.Contains(record.removed, strconv.Itoa(2)) {
		t.Fatalf("pass removed %v, want unrelated row 2 and neither unproven candidate", record.removed)
	}
}

// newCandidateFaultPass binds a private supervisor over a queue of ended rows
// and records the rows removed by the pass.
func newCandidateFaultPass(t *testing.T) (*Client, *candidateFaultRecorder) {
	t.Helper()
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	writeLargePrivateQueue(t, fixture.StateRoot, true)
	record := &candidateFaultRecorder{}
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "remove") {
			record.mu.Lock()
			record.removed = append(record.removed, event.Argv[len(event.Argv)-1])
			record.mu.Unlock()
		}
	}
	return client, record
}

// A custody owner that could not prove one candidate reports it beside its
// other faults. That candidate is withheld from authorization and removal in
// the same pass, while the unrelated row is still removed and the other
// custody fault still fails the attempt.
func TestCustodyCandidateErrorWithholdsOnlyItsRow(t *testing.T) {
	client, record := newCandidateFaultPass(t)
	custodyFault := errors.New("custody pool root is missing")
	client.options.PrivateTerminalCustodyReleaser = func(context.Context, string, supervisorref.SupervisorRef, PrivateTerminalCustodyScope) error {
		return errors.Join(uncertainCandidate(3), custodyFault)
	}
	client.options.SuccessfulCleanupAuthorizer = func(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
		record.mu.Lock()
		defer record.mu.Unlock()
		record.authorized = append(record.authorized, jobIDs(jobs))
		return PrivateQueueCleanupPlan{RemoveIDs: []int64{3, 4}}, nil
	}
	run := newPrivateQueueMaintenanceRun(client, false)
	err := run.cleanBegunGeneration(t.Context(), true)
	if !errors.Is(err, custodyFault) || !errors.Is(err, prooferr.ErrUncertainDurability) || !slices.Equal(reportedCandidateIDs(err), []int64{3}) {
		t.Fatalf("pass over a custody candidate error = %v, want the custody fault and the uncertainty of candidate 3", err)
	}
	if len(record.authorized) != 1 || slices.Contains(record.authorized[0], 3) {
		t.Fatalf("authorization saw %v, want no candidate whose custody proof failed", record.authorized)
	}
	if slices.Contains(record.removed, "3") || !slices.Contains(record.removed, "4") {
		t.Fatalf("pass removed %v, want row 4 and not row 3", record.removed)
	}
}

// A capture that recorded candidate errors and then failed to finish its
// queue writer intent hands nothing on, but the pass still reports those
// errors beside the lock fault, and each candidate error once even when it was
// inherited from an earlier capture of the pass.
func TestFailedCaptureFinishKeepsCandidateErrorsOnce(t *testing.T) {
	lockFault := errors.New("injected writer intent finish failure")
	// failingPass prepares candidate errors from preparations and fails the
	// writer intent finish of the capture that made preparation number
	// failAt.
	failingPass := func(t *testing.T, failAt int, preparations map[int]int64, settling bool) *Client {
		t.Helper()
		client, _ := newCandidateFaultPass(t)
		prepared := 0
		client.options.PrivateTerminalEvidencePreparer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			prepared++
			if id, ok := preparations[prepared]; ok {
				return uncertainCandidate(id)
			}
			return nil
		}
		client.options.queueWriterFinishObserver = func() error {
			if prepared == failAt {
				prepared++
				return lockFault
			}
			return nil
		}
		client.options.SuccessfulCleanupAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
			return PrivateQueueCleanupPlan{Settling: settling}, nil
		}
		return client
	}
	assertReported := func(t *testing.T, err error, want []int64) {
		t.Helper()
		if !errors.Is(err, lockFault) || !errors.Is(err, prooferr.ErrUncertainDurability) || !slices.Equal(reportedCandidateIDs(err), want) {
			t.Fatalf("pass after a failed capture finish = %v reporting %v, want the lock fault and candidates %v once each", err, reportedCandidateIDs(err), want)
		}
	}
	t.Run("first capture", func(t *testing.T) {
		client := failingPass(t, 1, map[int]int64{1: 0}, false)
		assertReported(t, newPrivateQueueMaintenanceRun(client, false).cleanBegunGeneration(t.Context(), true), []int64{0})
	})
	t.Run("recapture", func(t *testing.T) {
		client := failingPass(t, 2, map[int]int64{1: 0, 2: 1}, true)
		assertReported(t, newPrivateQueueMaintenanceRun(client, false).cleanBegunGeneration(t.Context(), true), []int64{0, 1})
	})
	t.Run("inline pass", func(t *testing.T) {
		client := failingPass(t, 1, map[int]int64{1: 0}, false)
		_, err := client.cleanSuccessfulTasksPass(t.Context())
		assertReported(t, err, []int64{0})
	})
}
