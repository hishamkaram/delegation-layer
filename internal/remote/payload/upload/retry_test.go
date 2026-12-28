package upload_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

func TestRemoteUploadLostChunkAckResumesSameInput(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin := supervisorfixtureinspection.NewInspectionStore(t)
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file.txt"), []byte("input"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, origin, id, source, []string{"file.txt"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	exchange := transferfixture.NewExchange(destination, true)
	coordinator := remote.Coordinator{Exchange: exchange}
	if _, err = remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot); err == nil {
		t.Fatal("lost acknowledgment not surfaced")
	}
	cwd, err := remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(filepath.Join(cwd, "file.txt"))
	if err != nil || string(actual) != "input" {
		t.Fatalf("bytes=%q err=%v", actual, err)
	}
}

func TestRemoteUploadRefusesLinkedSnapshotAndResumes(t *testing.T) {
	ctx := transferbudget.Context(t)
	origin, id := transferfixture.SentOrigin(t)
	manifest, snapshot, err := remotesnapshot.LoadSnapshot(ctx, origin, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	destination := supervisorfixtureinspection.NewInspectionStore(t)
	intent := transferfixture.Intent(t, origin, destination, id, manifest)
	coordinator := remote.Coordinator{Exchange: transferfixture.NewExchange(destination, false)}
	if err = snapshot.Link("input", "alias"); err != nil {
		t.Fatal(err)
	}
	if cwd, uploadErr := remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot); uploadErr == nil || cwd != "" {
		t.Fatalf("linked snapshot uploaded to %q: %v", cwd, uploadErr)
	}
	if err = snapshot.Remove("alias"); err != nil {
		t.Fatal(err)
	}
	cwd, err := remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(filepath.Join(cwd, "input"))
	if err != nil || string(actual) != "frozen bytes" {
		t.Fatalf("resumed upload = %q, %v", actual, err)
	}
}
