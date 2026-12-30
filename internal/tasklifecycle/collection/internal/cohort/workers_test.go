package cohort

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// TestRunCohortEntersWorkersTogetherAndJoinsAll proves that the callbacks run
// concurrently and that Run joins all of them before it returns. It does
// not prove the start barrier itself: an unsynchronized concurrent runner also
// passes. One shared abort, closed by a hang-guard deadline and not a latency
// bound, releases every callback if they are serialized, so a serialized
// runner fails the assertion below instead of hanging.
func TestRunCohortEntersWorkersTogetherAndJoinsAll(t *testing.T) {
	const workers = 8
	var entered, finished atomic.Int64
	allIn := make(chan struct{})
	abort := make(chan struct{})
	guard := time.AfterFunc(hanglimit.Duration, func() { close(abort) })
	calls := make([]atomic.Int64, workers)
	errs := Run(workers, func(index int) error {
		calls[index].Add(1)
		if entered.Add(1) == workers {
			close(allIn)
		}
		select {
		case <-allIn:
		case <-abort:
			return errors.New("worker never saw all workers enter together")
		}
		finished.Add(1)
		return nil
	})
	if !guard.Stop() {
		<-abort
	}
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if got := finished.Load(); got != workers {
		t.Fatalf("finished before return = %d, want %d", got, workers)
	}
	for index := range calls {
		if got := calls[index].Load(); got != 1 {
			t.Fatalf("worker %d ran %d times, want 1", index, got)
		}
	}
}

func TestRunCohortReportsErrorsByIndex(t *testing.T) {
	failure := errors.New("worker 2 failed")
	errs := Run(4, func(index int) error {
		if index == 2 {
			return failure
		}
		return nil
	})
	for index, err := range errs {
		if (err != nil) != (index == 2) || (err != nil && !errors.Is(err, failure)) {
			t.Fatalf("errs[%d] = %v", index, err)
		}
	}
}
