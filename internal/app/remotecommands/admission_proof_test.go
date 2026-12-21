package remotecommands

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/localadmission"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/pinnedstores"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/proofbarrier"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/stagedinputs"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

// The protocol admits on the staged inputs it finds. A stage publisher can
// link readiness and stop before its barrier, and a protocol caller can then
// send the admission itself. With the stage journal unproven no task is
// created, and the same request creates one once the proof succeeds.
func TestRemoteAdmissionCreatesNoTaskOverUnprovenStagedInputs(t *testing.T) {
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("b", 32)
	brief := []byte("brief")
	intent := stagedinputs.Stage(t, origin, destination, id, brief)
	pin, err := destination.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Admission opens the journal without creating it, so its proof is the only barrier of that directory.
	fault := proofbarrier.Reject(filepath.Join(destination.Root, "remote-inputs", id), "injected stage journal barrier failure")
	local := &localadmission.Recorder{}
	client := Client{Stores: pinnedstores.Access{WriteFault: fault}, Local: local, pin: &pin}
	// Reconcile shares admission's input gate and local creation call, and
	// needs no resident supervisor.
	request := remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.Reconcile, Expected: &intent.Destination, Root: destination.Root, TaskID: id, Intent: &intent, Data: brief}
	response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: intent.Destination}

	refused := client.admitRemote(t.Context(), request, response)
	if refused.Failure == nil || refused.Failure.Code != "input_unavailable" || fault.Refused() != 1 || local.Admitted() != 0 {
		t.Fatalf("admission over an unproven stage journal = %+v after %d refused proofs and %d creations; want input_unavailable from one proof and no creation", refused.Failure, fault.Refused(), local.Admitted())
	}
	fault.Restore()
	admitted := client.admitRemote(t.Context(), request, response)
	if admitted.Failure != nil || admitted.TaskRecord != "created" || local.Admitted() != 1 {
		t.Fatalf("admission over a proven stage journal = %+v, record %q, %d creations; want one creation", admitted.Failure, admitted.TaskRecord, local.Admitted())
	}
}
