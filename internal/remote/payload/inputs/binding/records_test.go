package binding_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Admission creates a task on the stage owner and readiness records. A
// publisher can link readiness and stop before its barrier, so admission
// proves both: with the journal's barrier failing the inputs are refused, and
// a retry over a durable journal accepts them.
func TestRemoteAdmissionProvesStagedInputs(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("staged"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, origin, id, source, []string{"input.txt"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	if _, err = remoteupload.UploadInputs(ctx, remote.Coordinator{Exchange: transferfixture.NewExchange(destination, false)}, intent, manifest, snapshot); err != nil {
		t.Fatal(err)
	}
	digest := transferfixture.MustDigest(t, intent)

	fault := prooffixture.NewBarrier(filepath.Join(destination.Root, "remote-inputs", id), true)
	destination.SetFaultInjector(fault)
	t.Cleanup(func() { destination.SetFaultInjector(nil) })
	if err = binding.VerifyInputs(ctx, destination, intent, digest); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 {
		t.Fatalf("admission over an unproven stage journal = %v after %d refused proofs, want uncertain durability from one", err, fault.Refused())
	}
	fault.Disarm()
	if err = binding.VerifyInputs(ctx, destination, intent, digest); err != nil {
		t.Fatalf("admission over a proven stage journal = %v", err)
	}
}
