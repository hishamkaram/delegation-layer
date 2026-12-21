package remotecommands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/retiredadmission"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/localadmission"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/pinnedstores"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/proofbarrier"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/retiredcase"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// admissionServer serves origin requests through the destination's
// admission handler.
type admissionServer struct{ client Client }

func (s admissionServer) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	return s.client.admitRemote(ctx, request, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *request.Expected}), nil
}

// A retired destination task reports its admission as created without
// another add, and the origin persists that acceptance. Its tombstone
// publisher can stop before its barrier, and the closure and request reads
// are unproven until barriered, so each proof gates the answer: with one
// failing, acceptance stays unknown and nothing is persisted, and a healthy
// retry recognizes the same task.
func TestRetiredAdmissionIsAcceptedOnlyOnceProven(t *testing.T) {
	for _, proof := range []struct {
		name      string
		directory func(root, id string) string
	}{
		{"tombstone", func(root, id string) string { return filepath.Join(root, "remote-inputs", id) }},
		{"request and closure", func(root, id string) string { return filepath.Join(root, "tasks", id) }},
	} {
		t.Run(proof.name, func(t *testing.T) { assertRetiredAdmissionGatedByProof(t, proof.name, proof.directory) })
	}
}

// retiredAdmissionRun is one origin reconciling a retired destination task
// through a client whose proofs of one directory can fail.
type retiredAdmissionRun struct {
	name      string
	pin       taskdir.RootPin
	request   remoteprotocol.Request
	reference *remote.Reference
	client    Client
	fault     *proofbarrier.Failure
	local     *localadmission.Recorder
	accepted  string
}

// assertRetiredAdmissionGatedByProof fails the barriers of the directory a
// proof issues, then lets them succeed.
func assertRetiredAdmissionGatedByProof(t *testing.T, name string, directory func(root, id string) string) {
	t.Helper()
	origin, destination, reference, request := retiredcase.New(t)
	pin, err := destination.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fault := proofbarrier.Reject(directory(destination.Root, request.TaskID), "injected directory proof failure")
	local := &localadmission.Recorder{}
	run := retiredAdmissionRun{name: name, pin: pin, request: request, reference: reference, fault: fault, local: local, accepted: filepath.Join(origin.Root, "remote-refs", request.TaskID, "accepted.json")}
	run.client = Client{Stores: pinnedstores.Access{WriteFault: fault, ReadFault: fault}, Local: local, pin: &run.pin}
	run.assertRefused(t)
	fault.Restore()
	run.assertAccepted(t)
}

func (r retiredAdmissionRun) assertRefused(t *testing.T) {
	t.Helper()
	response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *r.request.Expected}
	if _, retired, err := (retiredadmission.Proof{Stores: r.client.Stores, Local: r.client.Local}).Admit(t.Context(), r.pin, r.request, response, nil); !errors.Is(err, prooferr.ErrUncertainDurability) || retired || r.fault.Refused() == 0 {
		t.Fatalf("retired admission over an unproven %s = %t, %v after %d refused proofs; want uncertain durability", r.name, retired, err, r.fault.Refused())
	}
	refused, err := remote.Coordinator{Exchange: admissionServer{r.client}}.Reconcile(t.Context(), r.reference)
	if err == nil || refused.TaskRecord != "unknown" || refused.Failure == nil || refused.Failure.Code != "retirement_evidence_unavailable" || r.local.Admitted() != 0 {
		t.Fatalf("reconcile over an unproven %s = %+v, %v with %d adds; want unknown acceptance and no add", r.name, refused, err, r.local.Admitted())
	}
	if _, err = os.Stat(r.accepted); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acceptance persisted over an unproven %s: %v", r.name, err)
	}
}

func (r retiredAdmissionRun) assertAccepted(t *testing.T) {
	t.Helper()
	admitted, err := remote.Coordinator{Exchange: admissionServer{r.client}}.Reconcile(t.Context(), r.reference)
	if err != nil || admitted.TaskRecord != "created" || !admitted.Existing || admitted.RequestSHA256 != r.request.IntentSHA256 || r.local.Admitted() != 0 {
		t.Fatalf("reconcile over a proven %s = %+v, %v with %d adds; want the existing task without an add", r.name, admitted, err, r.local.Admitted())
	}
	if _, err = os.Stat(r.accepted); err != nil {
		t.Fatalf("acceptance over a proven %s was not persisted: %v", r.name, err)
	}
}
