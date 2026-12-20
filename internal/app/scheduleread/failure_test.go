package scheduleread

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestNativeSchedulerFailureReasonDoesNotHideOperationalFault(t *testing.T) {
	private := errors.New("private-path-or-error-canary")
	for _, test := range []struct {
		name                 string
		cause                error
		reason, code, action string
	}{
		{"absent", fs.ErrNotExist, "scheduler_not_initialized", "observation_failed", "stop_and_report"},
		{"migration", contract.ErrMigrationRequired, "scheduler_migration_required", "observation_failed", "stop_and_report"},
		{"busy", task.ErrLockBusy, "scheduler_busy", "control_busy", "retry_later"},
		{"unknown", private, "scheduler_observation_incomplete", "observation_failed", "stop_and_report"},
		{"mixed absence", errors.Join(fs.ErrNotExist, io.ErrUnexpectedEOF, private), "scheduler_observation_incomplete", "observation_failed", "stop_and_report"},
		{"mixed busy", errors.Join(task.ErrLockBusy, private), "scheduler_observation_incomplete", "observation_failed", "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, _, resultErr := nativeview.Failure(controlresponse.New("native-read"), openFailure(test.cause))
			failure := result.Failure
			if failure.ReasonCode != test.reason || failure.Code != test.code || failure.NextAction != test.action || failure.Stage != "scheduler" {
				t.Fatalf("scheduler reason changed owner finding: %+v", failure)
			}
			data, err := json.Marshal(failure)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("canary")) || !errors.Is(resultErr, test.cause) {
				t.Fatal("safe projection leaked or discarded original local cause")
			}
		})
	}
}

func TestNativeSchedulerQueryFailureNeverBorrowsStoreAbsence(t *testing.T) {
	private := errors.New("private-close-canary")
	for _, test := range []struct {
		name         string
		query, close error
		reason       string
	}{
		{"missing record", fs.ErrNotExist, nil, "scheduler_record_not_found"},
		{"wrapped missing record", fmt.Errorf("lookup: %w", fs.ErrNotExist), nil, "scheduler_record_not_found"},
		{"mixed lookup", errors.Join(fs.ErrNotExist, private), nil, "scheduler_observation_incomplete"},
		{"missing plus close fault", fs.ErrNotExist, private, "scheduler_observation_incomplete"},
		{"missing plus absent close", fs.ErrNotExist, fs.ErrNotExist, "scheduler_observation_incomplete"},
		{"close only absent", nil, fs.ErrNotExist, "scheduler_observation_incomplete"},
		{"busy lookup", task.ErrLockBusy, nil, "scheduler_busy"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, _, resultErr := nativeview.Failure(controlresponse.New("native-read"), queryFailure(test.query, test.close))
			if result.Failure.ReasonCode != test.reason {
				t.Fatalf("query failure misreported storage: %+v", result.Failure)
			}
			for _, cause := range []error{test.query, test.close} {
				if cause != nil && !errors.Is(resultErr, cause) {
					t.Fatal("query/close cause was discarded")
				}
			}
			data, err := json.Marshal(result.Failure)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("canary")) {
				t.Fatal("query failure leaked raw close diagnostics")
			}
		})
	}
}
