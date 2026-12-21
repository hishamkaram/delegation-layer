package responsejson_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

func TestControlFactProjectionPreservesCauseWithoutPublishingIt(t *testing.T) {
	cause := errors.New("private inherited content")
	err := &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: taskids.First, FactKind: "evidence_record", Name: "completion.json", ReasonCode: "evidence_missing", NextAction: "inspect_evidence", Cause: cause}
	if !errors.Is(err, cause) {
		t.Fatal("boundary lost original cause")
	}
	response := controlresponse.New("settle")
	var output bytes.Buffer
	if writeErr := responsejson.WriteResponse(&output, "settle", &response, err); writeErr != nil {
		t.Fatal(writeErr)
	}
	if bytes.Contains(output.Bytes(), []byte(cause.Error())) {
		t.Fatal("private native cause escaped projection")
	}
	var got controlresponse.Envelope
	if decodeErr := json.Unmarshal(output.Bytes(), &got); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if got.ControlFact == nil || got.ControlFact.Name != "completion.json" || got.ControlFact.ResourceKind != "inspection" {
		t.Fatalf("missing typed fact: %+v", got.ControlFact)
	}
}
