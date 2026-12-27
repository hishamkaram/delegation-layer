package app

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/boundresponse"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/origininventory"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
)

func TestConnectorOutputLegacyEncodingAndCapacitySelection(t *testing.T) {
	response := boundresponse.Shape()
	response.Raw = []logdescriptor.LogDescriptor{{Path: "retained legacy descriptor"}}
	response.Continuation = &controlresponse.Continuation{ContinueCommand: "retained legacy command"}
	want := boundresponse.Encode(t, response)
	var stdout, stderr bytes.Buffer
	result := commandResult{response: response, code: 3}
	if code := presentCommandResult(Arguments{Values: commandinput.Values{Command: response.Command, JSON: true, Connector: commandinput.ConnectorArguments{IncludeWorkspaceConstraint: true}}}, result, &stdout, &stderr); code != 3 || !bytes.Equal(stdout.Bytes(), want) {
		t.Fatalf("legacy JSON or exit code changed: exit=%d %s", code, &stderr)
	}
	for _, connector := range []bool{false, true} {
		large := controlresponse.New("status")
		large.Raw = []logdescriptor.LogDescriptor{{Path: strings.Repeat("x", controlrecord.MaxControlRecordSize)}}
		if connector {
			large.Connector = &connectorview.Response{}
		}
		stdout.Reset()
		arguments := Arguments{Values: commandinput.Values{Command: "status", JSON: true}}
		if !connector {
			arguments.Connector.ExpectedRoot = strings.Repeat("a", 64)
		}
		if code := presentCommandResult(arguments, commandResult{response: large}, &stdout, &stderr); code != 0 || stdout.Len() <= controlrecord.MaxControlRecordSize {
			t.Fatal("guarded selector did not cover guards and Connector independently")
		}
	}
	ordinary := controlresponse.New("logs")
	ordinary.Raw = []logdescriptor.LogDescriptor{{Path: strings.Repeat("x", controlrecord.MaxControlRecordSize)}}
	if err := responsejson.Write(&bytes.Buffer{}, ordinary); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) {
		t.Fatalf("ordinary 1R limit changed: %v", err)
	}
	schedule := controlresponse.New("schedule")
	schedule.Schedule = &scheduleview.Response{Request: &schedulerequest.Request{Config: taskrequest.TaskConfig{Model: strings.Repeat("x", controlrecord.MaxControlRecordSize)}}}
	if err := responsejson.Write(&bytes.Buffer{}, schedule); err != nil {
		t.Fatalf("ordinary schedule 2R exception changed: %v", err)
	}
}

func TestConnectorOutputPolicyComesFromValidatedOriginAndSurvivesFailures(t *testing.T) {
	for _, command := range []string{"dispatch", "collect", "cancel", "resolve", "status", "result"} {
		t.Run(command, func(t *testing.T) {
			arguments := connectorOutputArguments(t, command, "bound")
			result := runCommandContext(t.Context(), arguments, Dependencies{Environment: []string{}})
			if result.connectorOutput != connectorview.Binding || result.err == nil || result.code == 0 {
				t.Fatalf("validated origin policy was lost before a receipt: policy=%d err=%v code=%d", result.connectorOutput, result.err, result.code)
			}
			cleanupErr := errors.New("owned cleanup failed")
			mergeCommandClose(&result, func() error { return cleanupErr })
			if result.connectorOutput != connectorview.Binding || result.code != 1 || !errors.Is(result.err, cleanupErr) {
				t.Fatal("cleanup replaced presentation policy or failure truth")
			}
		})
	}
	arguments := connectorOutputArguments(t, "resolve", "bound")
	if err := loadConnectorOrigin(t.Context(), &arguments, Dependencies{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(arguments.Connector.OriginFile); err != nil {
		t.Fatal(err)
	}
	if err := loadConnectorOrigin(t.Context(), &arguments, Dependencies{}); err != nil || arguments.connectorOutput != connectorview.Binding {
		t.Fatalf("cached validated Origin was reread: %v", err)
	}
}

func TestConnectorOutputInvalidOriginAndReceiptDoNotSelectBindingProjection(t *testing.T) {
	arguments := connectorOutputArguments(t, "resolve", "bound")
	origin := taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "invalid operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64), Binding: "bound"}
	writeConnectorOutputJSON(t, arguments.Connector.OriginFile, origin)
	result := runCommandContext(t.Context(), arguments, Dependencies{Environment: []string{}})
	if result.err == nil || result.connectorOutput != connectorview.Legacy {
		t.Fatal("an unvalidated Origin selected the binding projection")
	}
	result.response.Connector = &connectorview.Response{Receipt: &connectorselect.Receipt{Origin: origin}}
	if responsejson.SelectPolicy(arguments.Values, result.response, result.connectorOutput).Connector != connectorview.Legacy {
		t.Fatal("presentation inferred binding mode from a receipt")
	}
}

func TestConnectorOutputContinuationEitherValidatedOriginSelectsProjection(t *testing.T) {
	for _, bindings := range [][2]string{{"", ""}, {"bound", ""}, {"", "bound"}, {"bound", "bound"}} {
		t.Run(bindings[0]+"/"+bindings[1], func(t *testing.T) {
			arguments := connectorOutputArguments(t, "continue", bindings[0])
			fresh := taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "successor", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("b", 64), Binding: bindings[1]}
			arguments.Connector.SuccessorOriginFile = filepath.Join(t.TempDir(), "successor.json")
			writeConnectorOutputJSON(t, arguments.Connector.SuccessorOriginFile, fresh)
			result := continueTaskContext(t.Context(), arguments, Dependencies{Environment: []string{}})
			want := connectorview.Legacy
			if bindings[0] != "" || bindings[1] != "" {
				want = connectorview.Binding
			}
			if result.connectorOutput != want || result.err == nil {
				t.Fatalf("two-Origin continuation selected policy=%d want=%d err=%v", result.connectorOutput, want, result.err)
			}
			for _, path := range []string{arguments.Connector.OriginFile, arguments.Connector.SuccessorOriginFile} {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			var output bytes.Buffer
			if code := presentCommandResult(arguments, result, &output, io.Discard); code != result.code || output.Len() == 0 {
				t.Fatal("presentation reread Origins or changed the continuation failure")
			}
		})
	}
}

func TestConnectorOutputInventoryUsesLegacyProjectionAndGuardedCapacity(t *testing.T) {
	const record = controlrecord.MaxControlRecordSize
	root := rootrecord.RootRecord{SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), CreatedAt: "2026-11-21T00:00:00Z"}
	for range (record - 4096) / (len(rootfeature.NamespaceMutationFeature) + len(rootfeature.NamespaceAdmissionFeature) + 6) {
		root.RequiredFeatures = append(root.RequiredFeatures, rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature)
	}
	if err := rootrecord.ValidateRootRecord(&root); err != nil {
		t.Fatal(err)
	}
	before, err := controlrecord.MarshalCanonical(root)
	if err != nil {
		t.Fatal(err)
	}
	response := boundresponse.Shape()
	response.Command = "origin"
	response.Connector.Features = root.RequiredFeatures
	response.Connector.Receipt.Origin.Binding = strings.Repeat("b", record-4096)
	response.Connector.Inventory = &origininventory.Page{Entries: []origininventory.Entry{{TaskID: response.TaskID, Resolution: "permanently_refused", Origin: response.Connector.Receipt.Origin.Clone(), Receipt: response.Connector.Receipt, SpecSHA256: strings.Repeat("a", 64), BriefSHA256: strings.Repeat("b", 64)}}, NextCursor: response.TaskID, MembershipSHA256: strings.Repeat("a", 64), CompletenessReceipt: strings.Repeat("b", 64)}
	// Inventory carries the receipt inside its one entry, never beside it.
	response.Connector.Receipt = nil
	want := boundresponse.Encode(t, response)
	var output bytes.Buffer
	arguments := Arguments{Values: commandinput.Values{Command: "origin", JSON: true, Connector: commandinput.ConnectorArguments{ExpectedRoot: strings.Repeat("a", 64), IncludeWorkspaceConstraint: true}}}
	if code := presentCommandResult(arguments, commandResult{response: response}, &output, io.Discard); code != 0 || !bytes.Equal(output.Bytes(), want) || len(want) > 4*record {
		t.Fatalf("single-entry inventory changed or exceeded guarded capacity: code=%d bytes=%d", code, len(want))
	}
	after, err := controlrecord.MarshalCanonical(root)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("inventory presentation changed the duplicate root features")
	}
	bound := responsejson.ProjectConnectorOutput(response, connectorview.Binding)
	if len(bound.Connector.Features) != 2 || len(root.RequiredFeatures) == 2 || !bytes.Equal(before, after) {
		t.Fatal("binding feature deduplication mutated the root record")
	}
	response.Connector.Inventory.Entries = append(response.Connector.Inventory.Entries, response.Connector.Inventory.Entries[0])
	output.Reset()
	policy := responsejson.SelectPolicy(arguments.Values, response, connectorview.Legacy)
	if err = responsejson.WriteWithPolicy(&output, "origin", &response, nil, policy); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) || output.Len() != 0 {
		t.Fatal("multi-entry inventory overflow skipped entries or hid failure")
	}
}

func connectorOutputArguments(t *testing.T, command, binding string) Arguments {
	t.Helper()
	origin := taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "prior", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64), Binding: binding}
	file := filepath.Join(t.TempDir(), "origin.json")
	writeConnectorOutputJSON(t, file, origin)
	return Arguments{Values: commandinput.Values{Command: command, JSON: true, Root: filepath.Join(t.TempDir(), "missing"), TaskID: strings.Repeat("a", 32), SuccessorTaskID: strings.Repeat("b", 32), Connector: commandinput.ConnectorArguments{
		ControlTimeout: commandinput.DefaultConnectorControlTimeout, OriginFile: file, ExpectedRoot: strings.Repeat("a", 64), ExpectedProjectSHA256: strings.Repeat("b", 64), ExpectedSpecSHA256: strings.Repeat("c", 64),
	}}}
}

func writeConnectorOutputJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, path, data)
}
