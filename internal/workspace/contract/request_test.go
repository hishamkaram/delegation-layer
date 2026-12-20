package contract_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/internal/operationfixture"
)

func TestOperationRequestHistoricalKindsKeepCanonicalDigests(t *testing.T) {
	historical := map[string]string{
		contract.OperationProvision: "dbcc08af17c014a0b6bad2720c3228358010f6d3510596f7293ad8fb4294a66f",
		contract.OperationCapture:   "27c367f214d1f16117250ae4ec19e5204ad110829472dbb4deefbcde06cdcd21",
		contract.OperationVerify:    "1f5b3616fa9e24d029f4815f3ed0960576de15aa83914105df65aad2ec58c3c7",
		contract.OperationRemove:    "8e959a48d758e87fa37dc22a21b22aec3db296718cbf42fae98357194e782863",
		contract.OperationForget:    "e286566de374bed41635ddf97d6588a45e40445d932e3e58f5c9619447b279c9",
	}
	for kind, digest := range historical {
		t.Run(kind, func(t *testing.T) {
			request := operationfixture.Historical(kind)
			if _, err := contract.ValidateOperation(request, request.RootID); err != nil {
				t.Fatalf("historical %s request is invalid: %v", kind, err)
			}
			data, err := controlrecord.MarshalCanonical(request)
			if err != nil {
				t.Fatal(err)
			}
			if got := taskdigest.ComputeSHA256(data); got != digest {
				t.Fatalf("canonical digest=%s, want historical %s:\n%s", got, digest, data)
			}
			var decoded contract.OperationRequest
			if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
				t.Fatalf("historical bytes no longer decode strictly: %v", err)
			}
			if decoded.Checkpoint != nil || !reflect.DeepEqual(decoded, request) {
				t.Fatalf("decoded=%+v, want %+v", decoded, request)
			}
		})
	}
}

func TestCheckpointRequestRoundTripsSelection(t *testing.T) {
	for _, request := range []contract.OperationRequest{operationfixture.CheckpointRequest(operationfixture.OrdinarySelection()), operationfixture.CheckpointRequest(&contract.CheckpointSelection{Kind: contract.CheckpointManaged})} {
		data, err := controlrecord.MarshalCanonical(request)
		if err != nil {
			t.Fatal(err)
		}
		var decoded contract.OperationRequest
		if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
			t.Fatalf("checkpoint request does not decode strictly: %v\n%s", err, data)
		}
		if !reflect.DeepEqual(decoded, request) {
			t.Fatalf("decoded=%+v, want %+v", decoded, request)
		}
	}
	managed, err := controlrecord.MarshalCanonical(operationfixture.CheckpointRequest(&contract.CheckpointSelection{Kind: contract.CheckpointManaged}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(managed), `"checkpoint":{"kind":"managed"}}`+"\n") {
		t.Fatalf("managed selection duplicated caller state: %s", managed)
	}
}

func TestValidateOperationKeepsEarlierKindsWorkspaceScoped(t *testing.T) {
	for _, kind := range []string{contract.OperationProvision, contract.OperationCapture, contract.OperationVerify, contract.OperationRemove, contract.OperationForget} {
		t.Run(kind, func(t *testing.T) {
			for _, selection := range []*contract.CheckpointSelection{operationfixture.OrdinarySelection(), {Kind: contract.CheckpointManaged}} {
				request := operationfixture.Historical(kind)
				request.Checkpoint = selection
				if _, err := contract.ValidateOperation(request, request.RootID); !errors.Is(err, taskfault.ErrIdentityMismatch) {
					t.Fatalf("%s accepted checkpoint selection %+v: %v", kind, selection, err)
				}
			}
			request := operationfixture.Historical(kind)
			request.WorkspaceID = ""
			if _, err := contract.ValidateOperation(request, request.RootID); !errors.Is(err, recordid.ErrInvalidTaskID) {
				t.Fatalf("%s without workspace error=%v, want invalid task ID", kind, err)
			}
		})
	}
}
