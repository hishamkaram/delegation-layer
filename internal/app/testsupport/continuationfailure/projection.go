package continuationfailure

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func Original(t *testing.T, err, cause error, heldLease bool, privateDetail string) {
	t.Helper()
	if cause != nil {
		var original *fs.PathError
		if !errors.Is(err, cause) || !errors.As(err, &original) || original.Path != privateDetail {
			t.Fatalf("refusal lost original cause or type: %v", err)
		}
	}
	if heldLease {
		causeassert.Require(t, "refusal lost runner lease cause", err, task.ErrSessionBusy)
	}
}

func Public(t *testing.T, envelope controlresponse.Envelope, cause error, code, reason, privateDetail string) {
	t.Helper()
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "dispatch", &envelope, cause); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), privateDetail) {
		t.Fatal("public continuation failure exposed private cause")
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	// Dispatch has not reached its successor lookup at this boundary, so its
	// existing public record state remains unknown; the store proves no creation.
	if response.TaskID != strings.Repeat("7", 32) || response.TaskRecord != "unknown" || response.Failure == nil {
		t.Fatalf("refusal changed its predecessor-resolution envelope: %+v", response)
	}
	failure := response.Failure
	if failure.Code != code || failure.ReasonCode != reason || failure.Stage != "resolve-predecessor" || failure.NextAction != "stop_and_report" {
		t.Fatalf("failure = %+v; want %s/%s at resolve-predecessor with stop_and_report", failure, code, reason)
	}
}
