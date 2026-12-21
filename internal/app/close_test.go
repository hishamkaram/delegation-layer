package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceadmissionview"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func TestManagedAdmissionCloseFaultInvalidatesPendingRecovery(t *testing.T) {
	response := controlresponse.New("continue")
	response.TaskRecord = "not_created"
	result := failed(response, admissionfailure.WithStage("prepare-workspace", workspace.ErrPending), 3)
	result.code = workspaceadmissionview.Pending("/state", "", workspacedescription.Description{ID: strings.Repeat("b", 32), State: "busy"}, &result.response, result.code, result.err)
	mergeCommandClose(&result, func() error { return errors.New("concrete storage close fault") })
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if result.code != 1 || decoded.Failure == nil || decoded.Failure.NextAction != "stop_and_report" || decoded.Failure.Code != "workspace_preparation_failed" {
		t.Fatalf("new close fault retained a stale pending acknowledgement: %+v", decoded)
	}
}
