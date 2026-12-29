package originintent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// collect --out creates local download ownership from the recorded intent,
// so it proves the intent; a plain collect only reports and issues no proof.
func TestRemoteCollectWithOutputDirectoryProvesTheIntent(t *testing.T) {
	store, reference, id, fault := savedRemoteIntentFixture(t, nil, false)
	handle := remoteprotocol.Handle(id)

	report := Request{Command: "collect", Input: dispatch.Input{TaskID: handle}}
	if observed, observeErr := Resolve(t.Context(), report, store, id, reference, nil); observeErr != nil || observed.TaskID != id || fault.refused != 0 {
		t.Fatalf("plain collect = %+v, %v after %d refused proofs; want the observed intent without a proof", observed, observeErr, fault.refused)
	}
	download := Request{Command: "collect", Input: dispatch.Input{TaskID: handle}, OutputDirectory: t.TempDir()}
	refused, err := Resolve(t.Context(), download, store, id, reference, nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(refused, remoteprotocol.Intent{}) || fault.refused == 0 {
		t.Fatalf("collect --out over an unproven intent = %+v, %v after %d refused proofs; want uncertain durability and no intent", refused, err, fault.refused)
	}
	fault.armed = false
	if proven, proveErr := Resolve(t.Context(), download, store, id, reference, nil); proveErr != nil || proven.TaskID != id {
		t.Fatalf("collect --out over a proven intent = %+v, %v; want the intent", proven, proveErr)
	}
}

// savedRemoteIntentFixture saves one intent and arms a proof fault on its
// journal that fails with cause, or a plain failure when cause is nil.
func savedRemoteIntentFixture(t *testing.T, cause error, interactive bool) (*taskdir.Store, *remote.Reference, string, *intentProofFault) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	brief := []byte("hello")
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: store.RootID, TaskID: id, Device: "worker", Executable: "delegate", Destination: remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: "/var/state/delegate", RootID: strings.Repeat("e", 32)}, Provider: "claude:print", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m", Interactive: interactive}, RemoteCwd: "/work", Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}}
	reference, err := remote.OpenReference(t.Context(), store, id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = reference.SaveIntent(t.Context(), intent, brief); err != nil {
		t.Fatal(err)
	}
	fault := &intentProofFault{journal: filepath.Join(store.Root, "remote-refs", id), cause: cause, armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return store, reference, id, fault
}

// intentProofFault fails the barrier of one reference journal while armed.
type intentProofFault struct {
	faultfixture.BaseFaultInjector

	journal string
	cause   error
	armed   bool
	refused int
}

func (f *intentProofFault) OnDirBarrier(path string) error {
	if !f.armed || path != f.journal {
		return nil
	}
	f.refused++
	return errors.Join(errors.New("injected reference barrier failure"), f.cause)
}

// A dispatch replay validates the recorded intent; only its recorded absence
// starts a fresh preparation. A failed proof whose causes include ENOENT is
// returned as uncertainty, with no preparation and no intent, and a retry
// over the proven intent replays it.
func TestRemoteDispatchReplayDoesNotTreatAFailedIntentProofAsAbsence(t *testing.T) {
	store, reference, id, fault := savedRemoteIntentFixture(t, os.ErrNotExist, false)
	replay := dispatch.Input{TaskID: id, Device: "worker", RemoteExecutable: "delegate", Provider: "claude:print", BriefBytes: []byte("hello"), RemoteCwd: "/work", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}}
	// No SSH configuration is given: a replay never resolves a device, so
	// only a wrongly started fresh preparation could reach one.
	refused, err := prepareRemoteReference(t.Context(), replay, store, id, nil, reference, nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, os.ErrNotExist) || !reflect.DeepEqual(refused, remoteprotocol.Intent{}) || fault.refused != 1 {
		t.Fatalf("replay over an unproven intent = %+v, %v after %d refused proofs; want the uncertainty and no intent", refused, err, fault.refused)
	}
	fault.armed = false
	if replayed, replayErr := prepareRemoteReference(t.Context(), replay, store, id, nil, reference, nil); replayErr != nil || replayed.TaskID != id {
		t.Fatalf("replay over a proven intent = %+v, %v; want the recorded intent", replayed, replayErr)
	}
}

// The mode of a remote task is settled where it is sent from, and the saved
// intent keeps it. A repeat that names no mode finds that task; one that names
// the opposite mode is refused.
func TestRemoteDispatchReplayAcceptsAnOmittedOrMatchingMode(t *testing.T) {
	// Older versions saved no mode for an ordinary task. That is still its form.
	if saved, err := json.Marshal(taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}); err != nil || strings.Contains(string(saved), "interactive") {
		t.Fatalf("ordinary task is saved as %s, %v", saved, err)
	}
	for _, saved := range []bool{false, true} {
		for _, choice := range []struct{ interactive, omitted, conflict bool }{
			{omitted: true}, {interactive: saved}, {interactive: !saved, conflict: true},
		} {
			t.Run(fmt.Sprintf("saved=%t interactive=%t omitted=%t", saved, choice.interactive, choice.omitted), func(t *testing.T) {
				store, reference, id, fault := savedRemoteIntentFixture(t, nil, saved)
				fault.armed = false
				replay := dispatch.Input{TaskID: id, Device: "worker", RemoteExecutable: "delegate", Provider: "claude:print", BriefBytes: []byte("hello"), RemoteCwd: "/work", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m", Interactive: choice.interactive}, InteractionOmitted: choice.omitted}
				intent, err := prepareRemoteReference(t.Context(), replay, store, id, nil, reference, nil)
				if errors.Is(err, remoteprotocol.ErrConflict) != choice.conflict || (err != nil) != choice.conflict || intent.Config.Interactive != saved {
					t.Fatalf("replay = interactive %t, %v; want the saved mode and conflict=%t", intent.Config.Interactive, err, choice.conflict)
				}
			})
		}
	}
}
