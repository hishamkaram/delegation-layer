package guiresult_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/guiresult"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
)

func TestGatewayUpgradeDecodeRejectsUnvalidatedConflictDetail(t *testing.T) {
	profile := "/selected/profile"
	result := guiupgrade.Result{ExitCode: 0, Response: json.RawMessage(`{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","source_conflict":{"stage":"/private/example","cause":"arbitrary"}}`)}
	_, reply, err := guiresult.Decode(profile, result, gatewayreply.Response{}, nil)
	if !errors.Is(err, guiupgrade.ErrRecord) || reply.SourceConflict != nil {
		t.Fatalf("consumer accepted unvalidated source_conflict: detail=%+v err=%v", reply.SourceConflict, err)
	}
}

func TestGatewayUpgradeDecodeValidatesConflictAssociation(t *testing.T) {
	for _, kind := range []string{"valid", "legacy", "unknown_stage", "unknown_cause", "wrong_pair", "success", "wrong_next_action", "wrong_exit"} {
		t.Run(kind, func(t *testing.T) {
			reply, code := guiConflictTransportFixture(kind)
			data, err := json.Marshal(reply)
			if err != nil {
				t.Fatal(err)
			}
			profile := reply.Profile
			_, observed, err := guiresult.Decode(profile, guiupgrade.Result{ExitCode: code, Response: data}, gatewayreply.Response{}, nil)
			if kind == "valid" || kind == "legacy" {
				if err != nil || observed.GUIExitCode == nil || *observed.GUIExitCode != 1 || !reflect.DeepEqual(observed.SourceConflict, reply.SourceConflict) {
					t.Fatalf("supported transport rejected: %+v %v", observed, err)
				}
			} else if !errors.Is(err, guiupgrade.ErrRecord) || observed.SourceConflict != nil {
				t.Fatalf("invalid transport accepted: %+v %v", observed, err)
			}
		})
	}
}

func guiConflictTransportFixture(kind string) (gatewayreply.Response, int) {
	reply := gatewayreply.Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: "/selected/profile", Failure: "gateway_source_conflict", NextAction: "inspect_same_profile", SourceConflict: &sourceconflict.SourceConflictDetail{Stage: sourceconflict.ConflictChildSource, Cause: sourceconflict.ConflictSavedSourceChanged}}
	code := 1
	switch kind {
	case "legacy":
		reply.SourceConflict = nil
	case "unknown_stage":
		reply.SourceConflict.Stage = "/private/example"
	case "unknown_cause":
		reply.SourceConflict.Cause = "arbitrary"
	case "wrong_pair":
		reply.SourceConflict.Cause = sourceconflict.ConflictRuntimePATHChanged
	case "success":
		reply.Failure = ""
		code = 0
	case "wrong_next_action":
		reply.NextAction = "other"
	case "wrong_exit":
		code = 3
	}
	return reply, code
}

func TestGatewayUpgradeEffectDecoderRejectsPassiveObservationMetadata(t *testing.T) {
	for _, kind := range []string{"absent", "null", "injected", "injected_invalid_exit"} {
		t.Run(kind, func(t *testing.T) {
			initial := gatewayreply.Response{SchemaVersion: 1, Command: "gateway", Action: "upgrade", Profile: "/selected/profile", Upgrade: &gatewayreply.UpgradeObservation{Phase: "preview"}}
			payload, exitCode := guiEffectDecoderMetadataFixture(kind)
			profile := initial.Profile
			_, reply, err := guiresult.Decode(profile, guiupgrade.Result{ExitCode: exitCode, Response: payload}, initial, nil)
			if kind == "injected" || kind == "injected_invalid_exit" {
				if !errors.Is(err, guiupgrade.ErrRecord) || !reflect.DeepEqual(reply, initial) {
					t.Fatalf("effecting decoder accepted passive observation metadata: reply=%+v err=%v", reply, err)
				}
				return
			}
			if err != nil || reply.GUIExitCode == nil || *reply.GUIExitCode != 0 || reply.Upgrade == nil || reply.Upgrade.Phase != "complete" || reply.Upgrade.InvocationObservation != nil {
				t.Fatalf("legacy effect metadata rejected: reply=%+v err=%v", reply, err)
			}
		})
	}
}

func guiEffectDecoderMetadataFixture(kind string) (json.RawMessage, int) {
	payload := `{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","upgrade":{"phase":"complete","supervisor":{"pending":false}}}`
	if kind != "absent" {
		payload = `{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","upgrade":{"phase":"complete","supervisor":{"pending":false},"invocation_observation":null}}`
	}
	if kind == "injected" || kind == "injected_invalid_exit" {
		payload = `{"schema_version":1,"command":"gateway","action":"upgrade","profile":"/selected/profile","upgrade":{"phase":"complete","supervisor":{"pending":false},"invocation_observation":{"state":"observed","progress":{"expected_operation":"/private/canary-operation","result":{"phase":"/private/canary-phase","operation_id":"/private/canary-operation"}}}}}`
	}
	exitCode := 0
	if kind == "injected_invalid_exit" {
		exitCode = -1
	}
	return json.RawMessage(payload), exitCode
}
