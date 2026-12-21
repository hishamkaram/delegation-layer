package presentation

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulequery"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
)

func TestScheduleQueryCloseFaultPreservesFactsAndSanitizesPresentation(t *testing.T) {
	const private = "private close fault /root/do-not-publish"
	closeFault := errors.New(private)
	response := controlresponse.New("schedule")
	response.RootID, response.TaskID = strings.Repeat("a", 32), strings.Repeat("b", 32)
	response.ScheduleExecution = &scheduleview.ExecutionResponse{
		Occurrence: scheduleview.OccurrenceResponse{TaskID: response.TaskID, ScheduleID: schedulefixture.ID, Reservation: "released"},
		Complete:   true, NextAction: "none", LocalEvidence: &scheduleview.ExecutionEvidenceResponse{
			Provenance: "validated_local", TaskPresence: "present", Publication: "committed",
			Payload: &taskpayload.PayloadDescriptor{Basename: "result.txt", Length: 42, SHA256: strings.Repeat("c", 64)},
		},
	}
	before, err := json.Marshal(response.ScheduleExecution)
	if err != nil {
		t.Fatal(err)
	}
	var want scheduleview.ExecutionResponse
	if err = json.Unmarshal(before, &want); err != nil {
		t.Fatal(err)
	}
	result := Outcome{Response: response}
	result.Response, result.Code, result.Err = schedulequery.AfterClose(result.Response, result.Code, result.Err, closeFault)
	if result.Code != 1 || !errors.Is(result.Err, closeFault) || result.Response.RootID != response.RootID || result.Response.TaskID != response.TaskID || !reflect.DeepEqual(result.Response.ScheduleExecution, &want) {
		t.Fatalf("close fault erased validated facts or cause: %+v", result)
	}
	assertScheduleQueryClosePresentation(t, result, private, &want)
}

func assertScheduleQueryClosePresentation(t *testing.T, result Outcome, private string, want *scheduleview.ExecutionResponse) {
	t.Helper()
	for _, jsonOutput := range []bool{true, false} {
		var stdout, stderr bytes.Buffer
		code := Write(commandinput.Values{Command: "schedule", ScheduleOptions: commandinput.ScheduleOptions{ScheduleAction: "execution"}, JSON: jsonOutput}, result, &stdout, &stderr)
		if code != 1 || strings.Contains(stdout.String(), private) || strings.Contains(stderr.String(), private) {
			t.Fatalf("raw close fault leaked in presentation: json=%t code=%d stdout=%s stderr=%s", jsonOutput, code, stdout.String(), stderr.String())
		}
		if jsonOutput {
			var decoded controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.ScheduleQueryError == nil || decoded.ScheduleQueryError.Code != "query_failed" || !reflect.DeepEqual(decoded.ScheduleExecution, want) {
				t.Fatalf("close fault lost classified error or result descriptor: %+v", decoded)
			}
		}
	}
}
