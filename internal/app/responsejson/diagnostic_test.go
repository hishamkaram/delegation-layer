package responsejson_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
)

func TestWriteJSONBoundsAndFlagsDiagnosticTruncation(t *testing.T) {
	response := controlresponse.New("logs")
	response.RootID = strings.Repeat("a", 32)
	response.TaskID = strings.Repeat("b", 32)
	response.Outcome = &taskoutcome.OutcomeRecord{SchemaVersion: task.SchemaVersion, RootID: response.RootID, TaskID: response.TaskID, Verdict: task.VerdictCommitted, Payload: taskpayload.PayloadDescriptor{Basename: "result.txt"}}
	response.Raw = []logdescriptor.LogDescriptor{{Path: "/tmp/raw/stdout", Available: true, Sealed: true}}
	response.Error = strings.Repeat("\\\"", commandoutput.MaxJSONResponseBytes)
	response.Stop = &controlresponse.Stop{Message: strings.Repeat("\\\"", commandoutput.MaxJSONResponseBytes)}
	response.Stops = []controlresponse.Stop{{Message: strings.Repeat("\\\"", commandoutput.MaxJSONResponseBytes)}}

	var output bytes.Buffer
	if err := responsejson.Write(&output, response); err != nil {
		t.Fatal(err)
	}
	if output.Len() > commandoutput.MaxJSONResponseBytes {
		t.Fatalf("JSON response exceeded bound: %d", output.Len())
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatalf("response was not complete JSON: %v", err)
	}
	if !decoded.ErrorTruncated || decoded.Stop == nil || !decoded.Stop.MessageTruncated || len(decoded.Stops) != 1 || !decoded.Stops[0].MessageTruncated {
		t.Fatalf("diagnostic truncation was not explicit: %+v", decoded)
	}
	if decoded.Outcome == nil || len(decoded.Raw) != 1 {
		t.Fatalf("authority or descriptors were dropped while bounding response: %+v", decoded)
	}
}
