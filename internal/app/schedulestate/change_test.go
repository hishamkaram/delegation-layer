package schedulestate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type pauseResult struct {
	response controlresponse.Envelope
	code     int
	err      error
}

func collectPause(response controlresponse.Envelope, code int, err error) pauseResult {
	return pauseResult{response: response, code: code, err: err}
}

type scheduleFaultStore struct {
	contract.Store
	writeErr error
	readErr  error
	reads    int
}

func (s *scheduleFaultStore) ChangeState(ctx context.Context, change contract.StateChange) error {
	if err := s.Store.ChangeState(ctx, change); err != nil {
		return err
	}
	return s.writeErr
}

func (s *scheduleFaultStore) GetSchedule(ctx context.Context, id string) (contract.Schedule, error) {
	s.reads++
	if s.reads > 1 && s.readErr != nil {
		return contract.Schedule{}, s.readErr
	}
	return s.Store.GetSchedule(ctx, id)
}

func TestScheduleUncertainWriteReportsIDAndJoinedFault(t *testing.T) {
	_, store, _ := schedulefixture.New(t)
	writeFault, readFault := errors.New("write cleanup fault"), errors.New("readback fault")
	faults := &scheduleFaultStore{Store: store, writeErr: writeFault, readErr: readFault}
	a := commandinput.Values{ScheduleAction: "pause", ScheduleID: schedulefixture.ID}
	result := collectPause(Change(t.Context(), faults, a, controlresponse.New("schedule"), time.Now().UTC()))
	if result.code != 1 || !errors.Is(result.err, writeFault) || !errors.Is(result.err, readFault) || faults.reads != 2 || result.response.Schedule.ID != schedulefixture.ID || result.response.Schedule.NextAction != "inspect_schedule" {
		t.Fatalf("result=%+v reads=%d", result, faults.reads)
	}
	item, err := store.GetSchedule(t.Context(), schedulefixture.ID)
	if err != nil || item.State != contract.StatePaused {
		t.Fatalf("committed state=%s err=%v", item.State, err)
	}
}

type scheduleBarrierStore struct {
	contract.Store
	entered chan<- struct{}
	release <-chan struct{}
}

func (s scheduleBarrierStore) ChangeState(ctx context.Context, change contract.StateChange) error {
	s.entered <- struct{}{}
	select {
	case <-s.release:
		return s.Store.ChangeState(ctx, change)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestScheduleConcurrentPauseUsesStoreCAS(t *testing.T) {
	root, first, _ := schedulefixture.New(t)
	state, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	second, err := schedulestorage.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := second.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	entered, release := make(chan struct{}, 2), make(chan struct{})
	results := make(chan pauseResult, 2)
	for _, store := range []contract.Store{first, second} {
		go func() {
			barrier := scheduleBarrierStore{Store: store, entered: entered, release: release}
			results <- collectPause(Change(ctx, barrier, commandinput.Values{ScheduleAction: "pause", ScheduleID: schedulefixture.ID}, controlresponse.New("schedule"), time.Now().UTC()))
		}()
	}
	for range 2 {
		select {
		case <-entered:
		case <-ctx.Done():
			close(release)
			for range 2 {
				<-results
			}
			t.Fatal("writers did not reach the store boundary")
		}
	}
	close(release)
	collected := [2]pauseResult{<-results, <-results}
	assertConcurrentPauseResults(t, first, collected)
}

func assertConcurrentPauseResults(t *testing.T, store contract.Store, collected [2]pauseResult) {
	t.Helper()
	successes := 0
	for _, result := range collected {
		if result.code == 0 {
			successes++
		} else if result.code != 1 || result.response.Schedule.ID != schedulefixture.ID {
			t.Fatalf("unexpected result: %+v", result)
		}
	}
	item, err := store.GetSchedule(t.Context(), schedulefixture.ID)
	if err != nil || item.State != contract.StatePaused || successes != 1 {
		t.Fatalf("successes=%d state=%s err=%v", successes, item.State, err)
	}
}
