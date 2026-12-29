// Package gatewaycontract_test checks output that the Gateway decodes strictly.
// A field the pinned Gateway does not declare makes it reject the whole reply,
// even after a task was created.
package gatewaycontract_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/gatewayschema"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceread"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestGatewayAcceptsEveryBindingField(t *testing.T) {
	var response controlresponse.Envelope
	setNonZero(t, reflect.ValueOf(&response).Elem())
	projected := responsejson.ProjectConnectorOutput(response, connectorview.Binding)
	if projected.TaskRecord == "" || projected.Failure == nil || projected.Outcome == nil {
		t.Fatal("projection dropped the fields under test; the check proves nothing")
	}
	// The Gateway never requests these; docs/connector-contract.md records it.
	projected.ExecutionAssurance, projected.ResultRange = nil, nil
	projected.Connector.ExecutionAssuranceFeature = ""
	requireAccepted(t, projected, "internal/connector", "cliResponse")
}

// A Gateway without a binding, and every task-read call, get the full reply.
// Only the interaction and failure parts are checked: the rest of a local reply
// never reaches these calls.
func TestGatewayAcceptsInteractionFieldsWithoutABinding(t *testing.T) {
	var response controlresponse.Envelope
	setNonZero(t, reflect.ValueOf(&response).Elem())
	source, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	projected := responsejson.ProjectConnectorOutput(response, connectorview.Legacy)
	if projected.Interaction == nil || len(projected.Events) == 0 || projected.TaskObservation == nil || projected.TaskRead == nil || projected.Failure == nil {
		t.Fatal("projection dropped the fields under test; the check proves nothing")
	}
	requireAccepted(t, controlresponse.Envelope{
		Interaction: projected.Interaction, Events: projected.Events, Delivery: projected.Delivery,
		TaskObservation: projected.TaskObservation, TaskRead: projected.TaskRead, Failure: projected.Failure,
	}, "internal/connector", "cliResponse")
	if after, err := json.Marshal(response); err != nil || string(after) != string(source) {
		t.Fatalf("projection changed the caller's response: %v", err)
	}
}

func TestGatewayAcceptsAWorkspaceHeldByATask(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	if _, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: strings.Repeat("7", 32), SHA256: taskdigest.ComputeSHA256([]byte("use"))}); err != nil {
		t.Fatal(err)
	}
	reader, err := store.RemoteReader(t.Context(), store.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	var one, list nativeread.Response
	if err := workspaceread.One(t.Context(), store, taskread.CatalogRequest{ID: resource.Request().WorkspaceID}, &one); err != nil {
		t.Fatal(err)
	}
	if err := workspaceread.Read(t.Context(), taskread.Workspaces, taskread.CatalogRequest{}, store.Root, reader, predicate.Default(), &list); err != nil {
		t.Fatal(err)
	}
	if one.Workspace == nil || one.Workspace.State != "busy" || list.Workspaces == nil || len(*list.Workspaces) != 1 || (*list.Workspaces)[0].State != "busy" {
		t.Fatalf("reads = %+v and %+v; want the busy workspace in both", one.Workspace, list.Workspaces)
	}
	requireAccepted(t, *one.Workspace, "internal/domain", "NativeWorkspacesDescription")
	requireAccepted(t, (*list.Workspaces)[0], "internal/domain", "NativeWorkspacesDescription")
}

func TestGatewayAcceptsEveryProvider(t *testing.T) {
	descriptions := nativecatalog.New().Descriptions()
	if len(descriptions) == 0 {
		t.Fatal("no provider to check")
	}
	for index := range descriptions {
		description := descriptions[index]
		description.DefaultInteractive = true
		requireAccepted(t, description, "internal/domain", "NativeProviderContractDescription")
	}
}

func requireAccepted(t *testing.T, output any, directory, name string) {
	t.Helper()
	data, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	if rejected := gatewayschema.Rejected(t, data, gatewayschema.Load(t, directory, name)); len(rejected) != 0 {
		t.Errorf("output has %v, which the pinned Gateway rejects", rejected)
	}
}

// setNonZero fills every exported field, nested ones included, so that no
// omitempty field escapes the check. A type that encodes itself gets its empty
// value, or stays unset when it refuses to encode that.
func setNonZero(t *testing.T, value reflect.Value) {
	t.Helper()
	switch kind := value.Kind(); {
	case encodesItself(value.Type()):
		if kind == reflect.Pointer {
			empty := reflect.New(value.Type().Elem())
			if _, err := json.Marshal(empty.Interface()); err == nil {
				value.Set(empty)
			}
		}
	case kind == reflect.String:
		value.SetString("x")
	case kind == reflect.Bool:
		value.SetBool(true)
	case value.CanInt():
		value.SetInt(1)
	case value.CanUint():
		value.SetUint(1)
	case value.CanFloat():
		value.SetFloat(1)
	case kind == reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
		setNonZero(t, value.Elem())
	case kind == reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 1, 1))
		setNonZero(t, value.Index(0))
	case kind == reflect.Map:
		name, element := reflect.New(value.Type().Key()).Elem(), reflect.New(value.Type().Elem()).Elem()
		setNonZero(t, name)
		setNonZero(t, element)
		value.Set(reflect.MakeMap(value.Type()))
		value.SetMapIndex(name, element)
	case kind == reflect.Struct:
		for index := range value.NumField() {
			if value.Type().Field(index).IsExported() {
				setNonZero(t, value.Field(index))
			}
		}
	default:
		t.Fatalf("no non-zero value for a field of kind %s", kind)
	}
}

func encodesItself(declared reflect.Type) bool {
	marshaler := reflect.TypeFor[json.Marshaler]()
	return declared.Implements(marshaler) || reflect.PointerTo(declared).Implements(marshaler)
}
