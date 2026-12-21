package capability_test

import (
	"bytes"
	"encoding/json"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"

	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
)

func TestTaskResponseEmbedsCapabilityProjection(t *testing.T) {
	response := controlresponse.New("dispatch")
	report := capabilityview.Report{
		Contract:      providercontract.RuntimeInspectionRevision,
		Provider:      "example:run",
		Status:        capabilityview.StatusReady,
		Verification:  capabilityview.VerificationRuntime,
		Version:       "arbitrary-release",
		RequiredFlags: []string{"--json"},
		ReasonCode:    capabilityview.ReasonReady,
		LiveAcceptance: capabilityview.LiveAcceptance{
			Status:         capabilityview.AcceptanceNotRun,
			Authentication: capabilityview.AuthenticationUnknown,
			ReasonCode:     capabilityview.ReasonNotRun,
		},
	}
	response.Capability = &report
	var output bytes.Buffer
	if err := responsejson.Write(&output, response); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Capability == nil || decoded.Capability.Status != capabilityview.StatusReady || decoded.Capability.Version != report.Version {
		t.Fatalf("dispatch response omitted capability projection: %+v", decoded)
	}
}
