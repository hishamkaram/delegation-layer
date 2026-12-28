package inputs_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

// A stage request for an operation that stages nothing is a protocol error.
// It is decided after the staged owner and manifest are proven for the
// stage's byte effects, so a failed proof leaves the uncertainty alone and a
// healthy one the protocol error.
func TestUnsupportedStageOperationIsAProtocolErrorOnlyOnceProven(t *testing.T) {
	staged := newStagedInputs(t)
	request := staged.commit
	request.Operation = remoteprotocol.Hello
	request.Transfer = &remoteprotocol.TransferRequest{Selector: "input:input.txt"}
	prooffixture.AssertVerdict(t, staged.destination, staged.journal, remoteprotocol.ErrProtocol, func() error {
		return staged.stage(t, request)
	})
}

// A first manifest stage without its manifest is a protocol error decided
// from the request and the owner's absence. Absence leaves nothing to prove,
// so the error is returned without a barrier even while proofs would fail.
func TestManifestStageWithoutAManifestIsAProtocolErrorWithoutAProof(t *testing.T) {
	ctx := transferbudget.Context(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("b", 32)
	fault := prooffixture.NewBarrier(filepath.Join(destination.Root, "remote-inputs", id), true)
	destination.SetFaultInjector(fault)
	t.Cleanup(func() { destination.SetFaultInjector(nil) })
	identity := remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: destination.Root, RootID: destination.RootID}
	request := remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.StageBegin, TaskID: id, IntentSHA256: strings.Repeat("c", 64), Expected: &identity, Root: destination.Root, Transfer: &remoteprotocol.TransferRequest{Selector: "manifest"}}
	response, err := remoteinputs.Stage(ctx, destination, request, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: identity})
	if !errors.Is(err, remoteprotocol.ErrProtocol) || fault.Refused() != 0 || response.Transfer != nil {
		t.Fatalf("manifest stage without a manifest = %v after %d refused proofs with receipt %+v; want the protocol error without a proof", err, fault.Refused(), response.Transfer)
	}
}
