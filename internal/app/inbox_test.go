package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestGuardedInteractionRejectsDifferentOriginBeforeInboxWrite(t *testing.T) {
	f := bindConnectorFixture(connectorfixture.Open(t))
	wrong := f.Origin
	wrong.OperationID = "different"
	a := Arguments{Values: commandinput.Values{Command: "steer", Root: f.Store.Root, TaskID: f.Request.TaskID, MessageOptions: commandinput.MessageOptions{MessageID: strings.Repeat("a", 32)}, BriefBytes: []byte("guidance"), Connector: commandinput.ConnectorArguments{ExpectedRoot: f.RootToken, ExpectedProject: f.ProjectToken}}, connectorOrigin: &wrong}
	before := taskfiles.Snapshot(t, f.Task.Dir)
	result := interactionCommandContext(context.Background(), a, f.deps.storeDependencies())
	if !errors.Is(result.err, task.ErrRequestConflict) {
		t.Fatalf("different origin reached interaction owner: %v", result.err)
	}
	if after := taskfiles.Snapshot(t, f.Task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("refused interaction changed task journal")
	}
}
