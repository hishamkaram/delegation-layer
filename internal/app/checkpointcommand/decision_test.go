package checkpointcommand

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/checkpointview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
)

var errInjectedCheckpointFault = errors.New("injected checkpoint fault")

// checkpointWire encodes result through the public JSON writer and decodes
// it into a generic map, so omitted fields are distinguishable from zeros.
func checkpointWire(t *testing.T, result Result) map[string]any {
	t.Helper()
	var stdout bytes.Buffer
	if err := responsejson.WriteResponse(&stdout, "checkpoint", &result.Response, result.Err); err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	checkpoint, ok := wire["checkpoint"].(map[string]any)
	if !ok {
		t.Fatalf("response has no checkpoint wrapper: %s", stdout.String())
	}
	return checkpoint
}

// wireText reads an optional string field; omitted and empty are equal.
func wireText(wire map[string]any, key string) string {
	if text, ok := wire[key].(string); ok {
		return text
	}
	return ""
}

// selectedRemovalCase is one exact-removal projection and its wire result.
type selectedRemovalCase struct {
	name     string
	selected *checkpointdescription.CheckpointRemovalDescription
	err      error
	code     int
	next     string
	state    string
}

func requireSelectedRemovalWire(t *testing.T, tc selectedRemovalCase, checkpointID string, result Result) {
	t.Helper()
	wire := checkpointWire(t, result)
	if result.Code != tc.code || wire["id"] != checkpointID || wire["operation_id"] != tc.selected.OperationID || wireText(wire, "next_action") != tc.next || wire["current"] != nil {
		t.Fatalf("result = exit %d %v; want exit %d next %q", result.Code, wire, tc.code, tc.next)
	}
	operation, shown := wire["operation"].(map[string]any)
	if shown != (tc.state != "") || (shown && operation["state"] != tc.state) {
		t.Fatalf("operation = %v, want state %q", wire["operation"], tc.state)
	}
	if (tc.code == 1) != (result.Err != nil) || (tc.err != nil && tc.code == 1 && !errors.Is(result.Err, tc.err)) {
		t.Fatalf("error = %v for exit %d", result.Err, result.Code)
	}
}

func TestCheckpointSelectedRemovalKeepsAuthenticatedIDThroughFaults(t *testing.T) {
	checkpointID, operationID := strings.Repeat("c", 32), strings.Repeat("d", 32)
	selected := func(state string) *checkpointdescription.CheckpointRemovalDescription {
		return &checkpointdescription.CheckpointRemovalDescription{OperationID: operationID, State: state}
	}
	cases := []selectedRemovalCase{
		{"concrete fault after authentication", selected(""), errInjectedCheckpointFault, 1, StopAndReport, ""},
		{"deadline joined with a concrete fault", selected(""), errors.Join(workspace.ErrPending, context.DeadlineExceeded, errInjectedCheckpointFault), 1, StopAndReport, ""},
		{"pending joined with an unknown observation", selected(checkpointdescription.CheckpointPending), errors.Join(workspace.ErrPending, queueprotocol.ErrUnknown), 1, StopAndReport, checkpointdescription.CheckpointPending},
		{"pure observation expiry", selected(""), errors.Join(workspace.ErrPending, context.DeadlineExceeded), 3, Watch, ""},
		{"clean receipt absence", selected(checkpointdescription.CheckpointPending), workspace.ErrPending, 3, Watch, checkpointdescription.CheckpointPending},
		{"qualified removal", selected(checkpointcontract.CheckpointNothingToRemove), nil, 0, "", checkpointcontract.CheckpointNothingToRemove},
		{"qualified unavailable attempt", selected(checkpointcontract.CheckpointUnavailable), nil, 1, StopAndReport, checkpointcontract.CheckpointUnavailable},
		{"unrecognized state", selected("guessed"), nil, 1, StopAndReport, "guessed"},
		{"unset state without an error", selected(""), nil, 1, StopAndReport, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := checkpointRemovalResult(controlresponse.New("checkpoint"), &checkpointview.Response{}, checkpointID, checkpointdescription.CheckpointDescription{}, tc.selected, tc.err)
			requireSelectedRemovalWire(t, tc, checkpointID, result)
		})
	}
	unauthenticated := checkpointRemovalResult(controlresponse.New("checkpoint"), &checkpointview.Response{}, checkpointID, checkpointdescription.CheckpointDescription{}, nil, taskfault.ErrIdentityMismatch)
	if wire := checkpointWire(t, unauthenticated); unauthenticated.Code != 1 || wire["id"] != nil || wire["operation_id"] != nil {
		t.Fatalf("unauthenticated selector = exit %d %v", unauthenticated.Code, wire)
	}
}

func TestCheckpointDescriptionSeparatesObservationFromRequestedCreation(t *testing.T) {
	id := strings.Repeat("c", 32)
	described := func(state string, removal *checkpointdescription.CheckpointRemovalDescription) checkpointdescription.CheckpointDescription {
		return checkpointdescription.CheckpointDescription{ID: id, Selection: workspace.CheckpointOrdinary, State: state, Removal: removal}
	}
	removalIn := func(state string) *checkpointdescription.CheckpointRemovalDescription {
		return &checkpointdescription.CheckpointRemovalDescription{OperationID: strings.Repeat("d", 32), Attempts: 1, State: state}
	}
	cases := []struct {
		name        string
		description checkpointdescription.CheckpointDescription
		err         error
		requested   bool
		code        int
		next        string
	}{
		{"observed unavailable creation", described(checkpointcontract.CheckpointUnavailable, nil), nil, false, 0, StopAndReport},
		{"requested unavailable creation", described(checkpointcontract.CheckpointUnavailable, nil), nil, true, 1, StopAndReport},
		{"observed failed latest removal", described(checkpointcontract.CheckpointCheckpointed, removalIn(checkpointcontract.CheckpointUnavailable)), nil, false, 0, StopAndReport},
		{"pending latest removal", described(checkpointcontract.CheckpointCheckpointed, removalIn(checkpointdescription.CheckpointPending)), workspace.ErrPending, false, 3, Watch},
		{"pending creation", described(checkpointdescription.CheckpointPending, nil), workspace.ErrPending, false, 3, Watch},
		{"unreadable description during pure expiry", checkpointdescription.CheckpointDescription{}, errors.Join(workspace.ErrPending, context.DeadlineExceeded), false, 3, Watch},
		{"deadline joined with a concrete fault", checkpointdescription.CheckpointDescription{}, errors.Join(workspace.ErrPending, context.DeadlineExceeded, errInjectedCheckpointFault), false, 1, StopAndReport},
		{"unrecognized creation state", described("guessed", nil), nil, false, 1, StopAndReport},
		{"no description without an error", checkpointdescription.CheckpointDescription{}, nil, false, 1, StopAndReport},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := checkpointDescriptionResult(controlresponse.New("checkpoint"), &checkpointview.Response{}, tc.description, tc.err, tc.requested)
			wire := checkpointWire(t, result)
			if result.Code != tc.code || wireText(wire, "next_action") != tc.next || (wire["current"] == nil) != (tc.description.ID == "") {
				t.Fatalf("result = exit %d %v; want exit %d next %q", result.Code, wire, tc.code, tc.next)
			}
			if tc.description.ID == "" && (wire["id"] != nil || strings.Contains(result.Response.Error, "usable")) {
				t.Fatalf("unreadable description invented facts: %v", wire)
			}
		})
	}
}

// requireUnauthorizedAction asserts a Begin result that borrowed no ID.
func requireUnauthorizedAction(t *testing.T, label string, result Result, done bool, code int, wantErr error, reason, next string) {
	t.Helper()
	wire := checkpointWire(t, result)
	if !done || result.Code != code || wire["id"] != nil || wire["operation_id"] != nil || wireText(wire, "reason_code") != reason || wireText(wire, "next_action") != next {
		t.Fatalf("%s = exit %d %v", label, result.Code, wire)
	}
	if (wantErr == nil) != (result.Err == nil) || (wantErr != nil && !errors.Is(result.Err, wantErr)) {
		t.Fatalf("%s error = %v, want %v", label, result.Err, wantErr)
	}
}

func TestCheckpointAcknowledgementSeparatesRefusedAndFailedActions(t *testing.T) {
	checkpoint, result, done := checkpointAcknowledgement(controlresponse.New("checkpoint"), checkpointCreateAction, "", workspaceacknowledgement.ActionAcknowledgement{}, workspace.ErrBusy)
	if checkpoint != nil {
		t.Fatalf("refused creation acknowledged %+v", checkpoint)
	}
	requireUnauthorizedAction(t, "refused busy creation", result, done, 3, nil, checkpointNotAuthorized, "retry_create")
	fault := errors.Join(workspace.ErrPending, errInjectedCheckpointFault)
	_, result, done = checkpointAcknowledgement(controlresponse.New("checkpoint"), checkpointRemoveAction, strings.Repeat("c", 32), workspaceacknowledgement.ActionAcknowledgement{}, fault)
	requireUnauthorizedAction(t, "unauthorized concrete removal fault", result, done, 1, errInjectedCheckpointFault, "", StopAndReport)
	_, result, done = checkpointAcknowledgement(controlresponse.New("checkpoint"), checkpointCreateAction, "", workspaceacknowledgement.ActionAcknowledgement{}, nil)
	requireUnauthorizedAction(t, "unacknowledged success", result, done, 1, task.ErrEvidenceFault, "", StopAndReport)
}

func TestCheckpointHumanOutputSeparatesHistoryFromSelection(t *testing.T) {
	latest := &checkpointdescription.CheckpointRemovalDescription{OperationID: strings.Repeat("e", 32), Attempts: 2, State: checkpointdescription.CheckpointPending}
	current := checkpointdescription.CheckpointDescription{
		ID: strings.Repeat("c", 32), Selection: workspace.CheckpointOrdinary, Cwd: "/repo path", State: checkpointcontract.CheckpointCheckpointed,
		CommitOID: strings.Repeat("1", 40), SnapshotRef: "refs/delegate/checkpoint", Removal: latest,
	}
	selected := &checkpointdescription.CheckpointRemovalDescription{OperationID: strings.Repeat("d", 32), Attempts: 2, State: checkpointcontract.CheckpointUnavailable, ReasonCode: checkpointcontract.CheckpointRemovalFailed}
	response := controlresponse.New("checkpoint")
	response.Checkpoint = &checkpointview.Response{ID: current.ID, OperationID: selected.OperationID, Current: &current, Operation: selected, NextAction: StopAndReport}
	var output strings.Builder
	if err := responsehuman.Write(&output, response); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"checkpoint_command id=" + current.ID + " operation_id=" + selected.OperationID + " next_action=stop_and_report\n",
		"checkpoint=" + current.ID + " selection=ordinary state=checkpointed usable=false commit=" + current.CommitOID + " ref=refs/delegate/checkpoint cwd=\"/repo path\"\n",
		"checkpoint_removal latest operation_id=" + latest.OperationID + " attempts=2 state=pending\n",
		"checkpoint_removal selected operation_id=" + selected.OperationID + " attempts=2 state=unavailable reason_code=checkpoint_removal_failed\n",
	} {
		if !strings.Contains(output.String(), line) {
			t.Fatalf("human output %q omits %q", output.String(), line)
		}
	}
}
