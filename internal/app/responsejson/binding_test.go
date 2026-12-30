package responsejson_test

import (
	"reflect"
	"testing"

	alertsummary "github.com/hishamkaram/delegation-layer/internal/alerts/summary"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/capability"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/successorview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func TestBindingProjectionRetainsNegotiatedTaskReadFields(t *testing.T) {
	view := &currentview.CurrentTaskObservation{Version: 1, Source: "native_current"}
	interaction := &taskinteraction.InteractionState{Cursor: 7}
	read := &taskread.Response{Version: 1, Operation: taskread.Events}
	projected := responsejson.ProjectConnectorOutput(controlresponse.Envelope{TaskObservation: view, Interaction: interaction, TaskRead: read, InteractionMode: interactionmode.Interactive, ContinuedBy: &successorview.Response{}, Activity: &activity.State{Name: activity.Working}, Alerts: &alertsummary.View{}}, connectorview.Binding)
	if !reflect.DeepEqual(projected.TaskObservation, view) || !reflect.DeepEqual(projected.Interaction, interaction) || !reflect.DeepEqual(projected.TaskRead, read) {
		t.Fatal("binding output stripped negotiated read facts")
	}
	if projected.InteractionMode != "" || projected.ContinuedBy != nil || projected.Activity != nil || projected.Alerts != nil {
		t.Fatal("binding output names a field that installed Gateways reject")
	}
}

func TestOnlyLocalCallersReceiveFieldsThatInstalledGatewaysReject(t *testing.T) {
	report := &capability.Report{}
	continued := &successorview.Response{}
	doing, alerts := &activity.State{Name: activity.Working}, &alertsummary.View{Desktop: alertsummary.On}
	response := controlresponse.Envelope{InteractionMode: interactionmode.Interactive, ContinuedBy: continued, Activity: doing, Alerts: alerts, Capability: report}
	if local := responsejson.ProjectConnectorOutput(response, connectorview.Local); local.InteractionMode != interactionmode.Interactive || local.ContinuedBy != continued || local.Activity != doing || local.Alerts != alerts {
		t.Fatal("local output lost the mode, the continuing tasks, the activity or the alerts")
	}
	legacy := responsejson.ProjectConnectorOutput(response, connectorview.Legacy)
	if legacy.InteractionMode != "" || legacy.ContinuedBy != nil || legacy.Activity != nil || legacy.Alerts != nil {
		t.Fatal("output for a Gateway without a binding names a field that installed Gateways reject")
	}
	if legacy.Capability != report {
		t.Fatal("output for a Gateway without a binding lost a field it has always received")
	}
}
