package scheduledefinition

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
)

type scheduleCreateFaultStore struct {
	contract.Store
	writeErr    error
	readErr     error
	beforeWrite bool
	writes      int
	reads       int
}

func (s *scheduleCreateFaultStore) CreateSchedule(ctx context.Context, definition contract.Definition) error {
	s.writes++
	if s.beforeWrite {
		return s.writeErr
	}
	if err := s.Store.CreateSchedule(ctx, definition); err != nil {
		return err
	}
	return s.writeErr
}

func (s *scheduleCreateFaultStore) GetSchedule(ctx context.Context, id string) (contract.Schedule, error) {
	s.reads++
	if s.readErr != nil {
		return contract.Schedule{}, s.readErr
	}
	return s.Store.GetSchedule(ctx, id)
}

func TestScheduleCreateUncertainWriteReadsOnceAndRetainsFaults(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	definition.ScheduleID = strings.Repeat("d", 32)
	writeFault := errors.New("commit cleanup fault")
	wrapped := &scheduleCreateFaultStore{Store: store, writeErr: writeFault}
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: definition.ScheduleID, State: contract.StateEnabled}
	result, code, cause := commit(t.Context(), wrapped, definition, response)
	if code != 1 || !errors.Is(cause, writeFault) || wrapped.writes != 1 || wrapped.reads != 1 || !result.Schedule.DefinitionMatched || result.Schedule.NextAction != "inspect_schedule" {
		t.Fatalf("result=%+v writes=%d reads=%d", result, wrapped.writes, wrapped.reads)
	}
	definition.ScheduleID = strings.Repeat("e", 32)
	readFault := errors.New("readback storage fault")
	wrapped = &scheduleCreateFaultStore{Store: store, writeErr: writeFault, readErr: readFault}
	response.Schedule = &scheduleview.Response{ID: definition.ScheduleID, State: contract.StateEnabled}
	result, code, cause = commit(t.Context(), wrapped, definition, response)
	if code != 1 || !errors.Is(cause, writeFault) || !errors.Is(cause, readFault) || wrapped.writes != 1 || wrapped.reads != 1 || result.Schedule.DefinitionMatched {
		t.Fatalf("result=%+v writes=%d reads=%d", result, wrapped.writes, wrapped.reads)
	}
}

func TestScheduleCreateUncertainWriteReadsAbsenceOnce(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	definition.ScheduleID = strings.Repeat("f", 32)
	writeFault := errors.New("pre-write storage fault")
	wrapped := &scheduleCreateFaultStore{Store: store, writeErr: writeFault, beforeWrite: true}
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: definition.ScheduleID, State: contract.StateEnabled}
	result, code, cause := commit(t.Context(), wrapped, definition, response)
	if code != 1 || !errors.Is(cause, writeFault) || !errors.Is(cause, os.ErrNotExist) || wrapped.writes != 1 || wrapped.reads != 1 || result.Schedule.ID != definition.ScheduleID || result.Schedule.DefinitionMatched || result.Schedule.NextAction != "inspect_schedule" {
		t.Fatalf("result=%+v writes=%d reads=%d", result, wrapped.writes, wrapped.reads)
	}
	if _, err := store.GetSchedule(t.Context(), definition.ScheduleID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent definition was created: %v", err)
	}
}
