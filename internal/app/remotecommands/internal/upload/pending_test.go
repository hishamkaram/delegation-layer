package upload

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/stagedinputs"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// uploadRecorder counts the requests an upload sends.
type uploadRecorder struct{ calls int }

func (r *uploadRecorder) Call(context.Context, remoteprotocol.Request) (remoteprotocol.Response, error) {
	r.calls++
	return remoteprotocol.Response{}, errors.New("unexpected upload request")
}

// journalProofFault fails the proof of one journal while armed. Opening a
// journal walks down its path and barriers it directly after its parent's
// entry in the grandparent; that creation barrier is not the fault's subject.
type journalProofFault struct {
	faultfixture.BaseFaultInjector

	journal  string
	armed    bool
	creating bool
	refused  int
}

func (f *journalProofFault) OnDirBarrier(path string) error {
	creating := f.creating
	f.creating = false
	if !f.armed || creating || path != f.journal {
		return nil
	}
	f.refused++
	return errors.New("injected journal proof failure")
}

func (f *journalProofFault) OnParentDirBarrier(path string) error {
	f.creating = path == filepath.Dir(filepath.Dir(f.journal))
	return nil
}

func (f *journalProofFault) OnPostLinkDirBarrier(string) error {
	f.creating = false
	return nil
}

// A recorded send skips the snapshot upload. Its publisher can stop before
// its barrier, so the skip proves the marker: with the proof failing the
// upload is neither skipped as done nor started, and a retry skips it.
func TestRemoteUploadSkipProvesTheSendMarker(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("b", 32)
	intent := stagedinputs.Stage(t, origin, destination, id, []byte("brief"))
	journal, err := origin.OpenRemoteReferenceContext(ctx, id, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = journal.PutContext(ctx, "send-intent.json", remote.SendIntent{IntentSHA256: strings.Repeat("c", 64)})
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	fault := &journalProofFault{journal: filepath.Join(origin.Root, "remote-refs", id), armed: true}
	origin.SetFaultInjector(fault)
	t.Cleanup(func() { origin.SetFaultInjector(nil) })
	exchange := &uploadRecorder{}
	err = Pending(ctx, origin, intent, remote.Coordinator{Exchange: exchange})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused == 0 || exchange.calls != 0 {
		t.Fatalf("upload skip over an unproven send marker = %v after %d refused proofs and %d requests; want uncertain durability and no request", err, fault.refused, exchange.calls)
	}
	fault.armed = false
	if err = Pending(ctx, origin, intent, remote.Coordinator{Exchange: exchange}); err != nil || exchange.calls != 0 {
		t.Fatalf("upload skip over a proven send marker = %v after %d requests; want the upload skipped", err, exchange.calls)
	}
}
