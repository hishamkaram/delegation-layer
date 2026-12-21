package responsejson_test

import (
	"testing"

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
	projected := responsejson.ProjectConnectorOutput(controlresponse.Envelope{TaskObservation: view, Interaction: interaction, TaskRead: read}, connectorview.Binding)
	if projected.TaskObservation != view || projected.Interaction != interaction || projected.TaskRead != read {
		t.Fatal("binding output stripped negotiated read facts")
	}
}
