package workspaceadmissionview_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceadmissionview"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func TestManagedAdmissionFailureSurvivesPublicJSONWriter(t *testing.T) {
	for _, command := range []string{"dispatch", "continue"} {
		for _, state := range []string{"provisioning", "busy", "preparation_failed"} {
			t.Run(command+"/"+state, func(t *testing.T) {
				assertManagedAdmissionWireRecovery(t, command, state)
			})
		}
	}
}

func assertManagedAdmissionWireRecovery(t *testing.T, command, state string) {
	t.Helper()
	response := controlresponse.New(command)
	response.TaskRecord = "not_created"
	operationID := strings.Repeat("a", 32)
	description := workspacedescription.Description{ID: strings.Repeat("b", 32), State: state}
	if state == "busy" {
		description.Path = "/checkout"
	}
	result, code, cause := commandfailure.Result(response, admissionfailure.WithStage("prepare-workspace", workspace.ErrPending), 3)
	code = workspaceadmissionview.Pending("/state", operationID, description, &result, code, cause)
	expected := *result.Failure
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, command, &result, cause); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Failure == nil || *decoded.Failure != expected {
		t.Fatalf("wire replaced workspace admission recovery: got %+v want %+v", decoded.Failure, expected)
	}
	if decoded.TaskRecord != "not_created" {
		t.Fatalf("wire changed task-record authority: %+v", decoded)
	}
	if state == "preparation_failed" {
		if code != 1 || decoded.Failure.NextAction != "stop_and_report" {
			t.Fatalf("failed preparation became retryable: %+v", decoded)
		}
	} else if code != 3 || decoded.Failure.NextAction != "watch_workspace" || decoded.Failure.RecoveryCommand != workspaceadmissionview.StatusCommand("/state", description.ID) {
		t.Fatalf("pending preparation lost retry authority: %+v", decoded)
	}
}

func TestManagedAdmissionConcreteFaultIsNotReplacedByPendingRecovery(t *testing.T) {
	response := controlresponse.New("continue")
	response.TaskRecord = "not_created"
	result, code, cause := commandfailure.Result(response, errors.Join(workspace.ErrPending, errors.New("concrete storage fault")), 1)
	code = workspaceadmissionview.Pending("/state", "", workspacedescription.Description{ID: strings.Repeat("b", 32), State: "busy"}, &result, code, cause)
	if result.Failure != nil || code != 1 {
		t.Fatalf("joined concrete fault became pending: %+v", result)
	}
}
