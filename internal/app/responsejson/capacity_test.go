package responsejson_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/app/presentation"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/successorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/boundresponse"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func TestConnectorOutputBindingProjectionKeepsEvidenceAndCopiesChangedValues(t *testing.T) {
	response := boundresponse.Shape()
	response.Outcome = &taskoutcome.OutcomeRecord{Usage: []taskusage.UsageMetadata{{Model: new("complete model")}}, Diagnostics: []outputdiagnostic.OutputDiagnostic{{Message: "sealed diagnostic"}}}
	response.Raw = []logdescriptor.LogDescriptor{{Path: strings.Repeat("auxiliary", controlrecord.MaxControlRecordSize)}}
	response.Continuation = &controlresponse.Continuation{ContinueCommand: "unused command"}
	response.Capability = &capabilityview.Report{Provider: "unused"}
	response.Team = &taskteam.TeamContext{TeamName: "unused"}
	before := boundresponse.Encode(t, response)
	projected := responsejson.ProjectConnectorOutput(response, connectorview.Binding)
	if !reflectConnectorOutputEvidence(projected, response) {
		t.Fatal("binding projection changed retained evidence")
	}
	if projected.Raw != nil || projected.Continuation != nil || projected.Capability != nil || projected.Team != nil || projected.Stops != nil {
		t.Fatal("binding projection retained auxiliary observations")
	}
	if projected.Failure.RecoveryCommand != "" || response.Failure.RecoveryCommand == "" || len(projected.Connector.Features) != 5 || len(response.Connector.Features) != 10 {
		t.Fatal("projection did not isolate recovery/feature changes")
	}
	if !bytes.Equal(before, boundresponse.Encode(t, response)) {
		t.Fatal("projection changed the original response")
	}
	var stdout, stderr bytes.Buffer
	result := presentation.Outcome{Response: response, Code: 4, ConnectorOutput: connectorview.Binding}
	if code := presentation.Write(commandinput.Values{Command: "collect", JSON: true, Connector: commandinput.ConnectorArguments{ExpectedRoot: response.RootID}}, result, &stdout, &stderr); code != 4 {
		t.Fatalf("projection changed rejection exit code: %d %s", code, &stderr)
	}
	if !bytes.Equal(before, boundresponse.Encode(t, response)) {
		t.Fatal("JSON presentation mutated the original response")
	}
}

func TestConnectorOutputBindingRejectsAuxiliaryRawOutsideTypedLogs(t *testing.T) {
	for _, response := range []controlresponse.Envelope{
		{Command: "logs"},
		{Command: "logs", TaskRead: &taskread.Response{Version: 1, Operation: taskread.Events}},
		{Command: "collect", TaskRead: &taskread.Response{Version: 1, Operation: taskread.Logs}},
	} {
		response.Raw = []logdescriptor.LogDescriptor{{Path: "auxiliary descriptor"}}
		projected := responsejson.ProjectConnectorOutput(response, connectorview.Binding)
		if projected.Raw != nil || !reflect.DeepEqual(projected.TaskRead, response.TaskRead) {
			t.Fatalf("unrelated raw field survived or typed read was lost: %+v", projected)
		}
	}
}

func reflectConnectorOutputEvidence(projected, original controlresponse.Envelope) bool {
	failure := *original.Failure
	failure.RecoveryCommand = ""
	return projected.Outcome == original.Outcome && projected.Payload == original.Payload && projected.ResultRange == original.ResultRange &&
		projected.Stop == original.Stop && projected.ExecutionAssurance == original.ExecutionAssurance &&
		projected.Connector.Receipt == original.Connector.Receipt && projected.Connector.ExecutionClosure == original.Connector.ExecutionClosure &&
		projected.Connector.OriginBarrier == original.Connector.OriginBarrier && projected.Connector.ResultRange == original.Connector.ResultRange &&
		reflect.DeepEqual(projected.Failure, &failure)
}

func TestConnectorOutputExpectedProjectUsesInputRecordBound(t *testing.T) {
	for _, size := range []int{controlrecord.MaxControlRecordSize, controlrecord.MaxControlRecordSize + 1} {
		_, err := commandparser.ParseArguments([]string{"resolve", strings.Repeat("a", 32), "--expected-root", strings.Repeat("b", 64), "--expected-project", strings.Repeat("p", size), "--expected-origin", "unused.json"})
		if size == controlrecord.MaxControlRecordSize && err != nil {
			t.Fatalf("record-sized project was refused by an arbitrary smaller cap: %v", err)
		}
		if size > controlrecord.MaxControlRecordSize && !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
			t.Fatalf("oversized project was not rejected at parse time: %v", err)
		}
	}
}

// This measures a populated conservative fixture, including mutually exclusive
// closure observations. Receipt strings share one task-record budget; the
// remaining request bytes receive the project-token base64 expansion. The
// measured remainder is evidence for this shape, not a universal exact maximum.
func TestConnectorOutputMeasuredEncoderRemainderAndExplicitOverflow(t *testing.T) {
	const record = controlrecord.MaxControlRecordSize
	response := boundresponse.Shape()
	response.Connector.ProjectToken = strings.Repeat("p", record)
	sharedReceiptBytes := connectorOutputReceiptStringBytes(t, response.Connector.Receipt)
	if sharedReceiptBytes >= record {
		t.Fatal("fixture exhausted the shared request-record budget before its project")
	}
	projectBytes := base64.RawURLEncoding.EncodedLen(record - sharedReceiptBytes)
	response.Connector.Receipt.ProjectToken = strings.Repeat("p", projectBytes)
	response.Outcome = connectorOutputBudgetOutcome(t, record)
	response.ResultRange.Data = bytes.Repeat([]byte{0xff}, int(resultread.MaxRangeBytes))
	data := boundresponse.Encode(t, responsejson.ProjectConnectorOutput(response, connectorview.Binding))
	// The outcome owner budget covers its value. Its key and separator
	// remain in the measured fixed remainder.
	outcomeBytes, err := json.Marshal(response.Outcome)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomeBytes) != record-1 {
		t.Fatal("outcome variable budget was not exercised exactly")
	}
	ranges := 2 * base64.StdEncoding.EncodedLen(int(resultread.MaxRangeBytes))
	requestBytes := projectBytes + sharedReceiptBytes
	maxRequestBytes := base64.RawURLEncoding.EncodedLen(record)
	remainder := len(data) - requestBytes - record - len(outcomeBytes) - ranges
	availableRemainder := 4*record - maxRequestBytes - record - len(outcomeBytes) - ranges
	if requestBytes > maxRequestBytes {
		t.Fatal("receipt variables exceeded their shared expanded request budget")
	}
	if remainder > availableRemainder || len(data) > 4*record {
		t.Fatalf("populated conservative envelope exceeds budget: remainder=%d available=%d total=%d", remainder, availableRemainder, len(data))
	}
	t.Logf("measured encoder fixture: remainder=%d; receipt variables=%d (shared non-project=%d); complete envelope=%d; limit=%d; two base64 ranges=%d", remainder, requestBytes, sharedReceiptBytes, len(data), 4*record, ranges)
	response.Error = strings.Repeat("\x01", record)
	response.Stop.Message = strings.Repeat("\\\"", record)
	var output bytes.Buffer
	policy := responsejson.Policy{Limit: 4 * record, Connector: connectorview.Binding}
	if err = responsejson.WriteWithPolicy(&output, response.Command, &response, nil, policy); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err = json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.ErrorTruncated || !decoded.Stop.MessageTruncated || !reflect.DeepEqual(decoded.Outcome, response.Outcome) || !reflect.DeepEqual(decoded.Connector.Receipt, response.Connector.Receipt) {
		t.Fatal("diagnostic bounding changed evidence or failed to report truncation")
	}
	response.Outcome.Usage[0].Model = new(strings.Repeat("m", 4*record))
	output.Reset()
	if err = responsejson.WriteWithPolicy(&output, response.Command, &response, nil, policy); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) || output.Len() != 0 {
		t.Fatalf("untrimmable overflow was not explicit and atomic: %v bytes=%d", err, output.Len())
	}
}

func TestContinuingTasksNeverCostTheResult(t *testing.T) {
	response := controlresponse.Envelope{Command: "collect", Error: strings.Repeat("e", 300), Outcome: connectorOutputBudgetOutcome(t, controlrecord.MaxControlRecordSize/2)}
	want := boundresponse.Encode(t, response)
	response.ContinuedBy = &successorview.Response{TaskIDs: []string{}, Error: "session_claims_unreadable"}
	full := boundresponse.Encode(t, response)
	for _, tc := range []struct {
		name  string
		limit int
		want  []byte
	}{{"enough room", len(full), full}, {"no room", len(full) - 1, want}} {
		var output bytes.Buffer
		if err := responsejson.WriteWithLimit(&output, response, tc.limit); err != nil || !bytes.Equal(output.Bytes(), tc.want) {
			t.Errorf("%s: %v, wrote %d bytes, want %d", tc.name, err, output.Len(), len(tc.want))
		}
	}
}

func connectorOutputReceiptStringBytes(t *testing.T, receipt *connectorselect.Receipt) int {
	t.Helper()
	options := receipt.ExecutionOptions
	values := []string{receipt.Origin.Binding, options.Provider, options.Permission, options.Model.Value, options.Effort.Value, receipt.WorkspaceConstraint.Token, receipt.WorkspaceConstraint.RelativeProject}
	var size int
	for _, value := range values {
		var output bytes.Buffer
		encoder := json.NewEncoder(&output)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(value); err != nil {
			t.Fatal(err)
		}
		// Contents are charged to the task-record variable budget. Quotes, keys
		// and separators remain in the measured presentation remainder.
		size += output.Len() - 3
	}
	return size
}

func connectorOutputBudgetOutcome(t *testing.T, budget int) *taskoutcome.OutcomeRecord {
	t.Helper()
	id, digest, model := strings.Repeat("a", 32), strings.Repeat("b", 64), ""
	outcome := &taskoutcome.OutcomeRecord{
		SchemaVersion: task.SchemaVersion, RootID: id, TaskID: id, SpecSHA256: digest, MetaSHA256: digest, EvidenceSHA256: digest,
		Verdict: task.VerdictCommitted, Predicate: predicateref.FixturePredicateRef(), Payload: taskpayload.PayloadDescriptor{Basename: "result.txt", Length: math.MaxInt64, SHA256: digest},
		Usage: []taskusage.UsageMetadata{{Scope: taskusage.UsageScopeTask, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, Model: &model}},
	}
	data, err := controlrecord.MarshalCanonical(outcome)
	if err != nil {
		t.Fatal(err)
	}
	model = strings.Repeat("m", budget-len(data))
	if err = taskoutcome.ValidateOutcomeRecord(outcome); err != nil {
		t.Fatal(err)
	}
	return outcome
}
