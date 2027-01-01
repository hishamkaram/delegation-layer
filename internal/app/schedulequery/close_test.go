package schedulequery

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"syscall"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestScheduleQueryCloseFaultReclassifiesWholeError(t *testing.T) {
	closeFault := errors.New("private concrete close failure")
	for _, testCase := range []struct {
		name     string
		prior    error
		closeErr error
		want     string
	}{
		{name: "busy_and_close_fault", prior: task.ErrLockBusy, closeErr: closeFault, want: "query_failed"},
		{name: "busy_in_close_join", closeErr: errors.Join(task.ErrLockBusy, closeFault), want: "query_failed"},
		{name: "identity_dominates", prior: task.ErrLockBusy, closeErr: errors.Join(taskfault.ErrIdentityMismatch, closeFault), want: "identity_mismatch"},
		{name: "evidence_dominates", prior: task.ErrLockBusy, closeErr: errors.Join(task.ErrEvidenceFault, closeFault), want: "invalid_evidence"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := controlresponse.New("schedule")
			response.ScheduleHistory = &scheduleview.HistoryResponse{ScheduleID: schedulefixture.ID, Entries: []scheduleview.HistoryEntry{}}
			result, code, cause := response, 0, error(nil)
			if testCase.prior != nil {
				result, code, cause = Failure(response, testCase.prior)
			}
			result, code, cause = AfterClose(result, code, cause, testCase.closeErr)
			if code != 1 || !errors.Is(cause, testCase.closeErr) || (testCase.prior != nil && !errors.Is(cause, testCase.prior)) || result.ScheduleHistory != response.ScheduleHistory {
				t.Fatalf("close error lost query facts or cause: %+v", result)
			}
			if result.ScheduleQueryError == nil || result.ScheduleQueryError.Code != testCase.want || strings.Contains(result.Error, "private") || strings.Contains(result.Error, "retry this read") {
				t.Fatalf("joined fault retained raw or retryable busy classification: %+v", result)
			}
		})
	}
}

func TestScheduleQuerySuccessfulCloseKeepsBusyClassification(t *testing.T) {
	result, code, cause := Failure(controlresponse.New("schedule"), task.ErrLockBusy)
	before, beforeCode, prior := result, code, cause
	result, code, cause = AfterClose(result, code, cause, nil)
	if code != beforeCode || !errors.Is(cause, prior) || !errors.Is(prior, cause) {
		t.Fatalf("successful close changed the query error: %+v", result)
	}
	if !reflect.DeepEqual(result, before) || result.ScheduleQueryError.Code != "database_busy" {
		t.Fatalf("successful close changed the actual busy refusal: %+v", result)
	}
}

func TestScheduleQueryNamesAMissingScheduleOnlyForTheWholeError(t *testing.T) {
	missing := &contract.NotFoundError{Kind: contract.ScheduleRecord, ID: schedulefixture.ID}
	if text := Explain(missing, nil); text != missing.Error() {
		t.Fatalf("the missing schedule is not named: %q", text)
	}
	if text := Explain(errors.Join(missing, &fs.PathError{Op: "open", Path: "private", Err: syscall.ENOENT}), nil); strings.Contains(text, schedulefixture.ID) || strings.Contains(text, "private") {
		t.Fatalf("the schedule hides another missing file: %q", text)
	}
}
