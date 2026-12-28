package payload

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
)

func TestRemoteSnapshotFrozenBeforeUploadAndLoadsWithoutOriginal(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file.txt"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	_, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, origin, id, source, []string{"file.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(source, "file.txt")); err != nil {
		t.Fatal(err)
	}
	manifest, snapshot, err := remotesnapshot.LoadSnapshot(ctx, origin, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	coordinator := remote.Coordinator{Exchange: transferfixture.NewExchange(destination, false)}
	cwd, err := remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = binding.VerifyInputs(ctx, destination, intent, transferfixture.MustDigest(t, intent)); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(filepath.Join(cwd, "file.txt"))
	if err != nil || string(actual) != "original" {
		t.Fatalf("bytes=%q err=%v", actual, err)
	}
	changed := intent
	changed.InputSHA256 = strings.Repeat("f", 64)
	if err = binding.VerifyInputs(ctx, destination, changed, transferfixture.MustDigest(t, intent)); err == nil {
		t.Fatal("changed input identity admitted")
	}
	changed = intent
	changed.StorageLayout = taskremote.RemoteDataOrganized
	if err = binding.VerifyInputs(ctx, destination, changed, transferfixture.MustDigest(t, intent)); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different layout verified staged inputs: %v", err)
	}
}

func TestRemoteSelfDelegationKeepsOriginSnapshotSeparate(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("f", 32)
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, store, id, source, []string{"input.txt"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := transferfixture.Intent(t, store, store, id, manifest)
	coordinator := remote.Coordinator{Exchange: transferfixture.NewExchange(store, false)}
	cwd, err := remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cwd, "input.txt"), []byte("remote edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	originBytes, err := snapshot.ReadFile("input.txt")
	if err != nil || string(originBytes) != "original" {
		t.Fatalf("execution copy changed retained origin snapshot: %q %v", originBytes, err)
	}
}
