package responsejson_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/capability"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func TestBindingProjectionRetainsNegotiatedTaskReadFields(t *testing.T) {
	view := &currentview.CurrentTaskObservation{Version: 1, Source: "native_current"}
	interaction := &taskinteraction.InteractionState{Cursor: 7}
	read := &taskread.Response{Version: 1, Operation: taskread.Events}
	projected := responsejson.ProjectConnectorOutput(controlresponse.Envelope{TaskObservation: view, Interaction: interaction, TaskRead: read, InteractionMode: interactionmode.Interactive}, connectorview.Binding)
	if projected.TaskObservation != view || projected.Interaction != interaction || projected.TaskRead != read {
		t.Fatal("binding output stripped negotiated read facts")
	}
	if projected.InteractionMode != "" {
		t.Fatal("binding output names a field that installed Gateways reject")
	}
}

func TestOnlyLocalCallersReceiveTheInteractionMode(t *testing.T) {
	report := &capability.Report{}
	response := controlresponse.Envelope{InteractionMode: interactionmode.Interactive, Capability: report}
	if local := responsejson.ProjectConnectorOutput(response, connectorview.Local); local.InteractionMode != interactionmode.Interactive {
		t.Fatal("local output lost the mode")
	}
	legacy := responsejson.ProjectConnectorOutput(response, connectorview.Legacy)
	if legacy.InteractionMode != "" {
		t.Fatal("output for a Gateway without a binding names a field that installed Gateways reject")
	}
	if legacy.Capability != report {
		t.Fatal("output for a Gateway without a binding lost a field it has always received")
	}
}
