package capture

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// A capture acts on the task's prepared request: it validates its selectors,
// checks closure, creates the capture journal and copies outputs. With that
// request unproven it does none of these: it returns uncertainty and no
// receipt, and leaves no capture records or copied outputs. A retry over a
// proven request captures.
func TestRemoteCaptureProvesItsPreparedRequestBeforeActing(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, td, request := newRemoteCaptureTask(t)
	if err := os.WriteFile(filepath.Join(request.CanonicalCwd, "result.txt"), []byte("sealed output"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskfixture.SeedClosure(t, td)
	outputs, err := remotedata.Path(request.Remote.StorageLayout, store.Root, store.RootID, request.TaskID, remotedata.Outputs)
	if err != nil {
		t.Fatal(err)
	}
	fault := prooffixture.NewBarrier(td.Dir, true)
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	refused, err := CaptureOutputs(ctx, store, td)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(refused, filereceipt.Receipt{}) || fault.Refused() == 0 {
		t.Fatalf("capture over an unproven prepared request = %+v, %v after %d refused proofs; want uncertain durability and no receipt", refused, err, fault.Refused())
	}
	if _, statErr := os.Lstat(filepath.Join(store.Root, "remote-captures", request.TaskID)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("capture journal created over an unproven prepared request: %v", statErr)
	}
	if _, statErr := os.Lstat(outputs); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("capture copied outputs to %s over an unproven prepared request: %v", outputs, statErr)
	}
	fault.Disarm()
	receipt, err := CaptureOutputs(ctx, store, td)
	if err != nil || len(receipt.Files) != 2 || receipt.Files[1].Status != "captured" {
		t.Fatalf("capture over a proven prepared request = %+v, %v; want the selected output captured", receipt, err)
	}
}

// A task with no remote outputs to capture returns before acting, so it
// proves nothing and issues no barrier.
func TestRemoteCaptureWithoutOutputsIssuesNoBarrier(t *testing.T) {
	for name, binding := range map[string]*taskremote.RemoteBinding{
		"local task":      nil,
		"no output paths": {OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64)},
	} {
		t.Run(name, func(t *testing.T) {
			store, td := newCaptureTaskWithBinding(t, binding)
			fault := prooffixture.NewBarrier(td.Dir, false)
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			receipt, err := CaptureOutputs(transferbudget.Context(t), store, td)
			if err != nil || !reflect.DeepEqual(receipt, filereceipt.Receipt{}) || fault.Barriers() != 0 {
				t.Fatalf("capture without outputs = %+v, %v after %d barriers; want an empty receipt and no barrier", receipt, err, fault.Barriers())
			}
		})
	}
}

func newCaptureTaskWithBinding(t *testing.T, binding *taskremote.RemoteBinding) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	store, seed, original := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID = strings.Repeat("e", 32)
	request.Remote = binding
	metadata := *meta
	metadata.TaskID = request.TaskID
	metadata.SpecSHA256 = ""
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), &metadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	return store, td
}
