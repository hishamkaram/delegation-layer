package collect

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Opening a recorded download directory is a native effect on an owner read
// the transaction still has to prove; its fault is kept beside that proof's
// failure.
func TestDownloadDirectoryFaultSurvivesAFailedOwnerProof(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	intent := remoteprotocol.Intent{TaskID: id, Destination: remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: "/var/state/delegate", RootID: strings.Repeat("e", 32)}}
	journal, err := store.OpenRemoteReferenceContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	out, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.OpenRoot(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := parent.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	open := func() error {
		return journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
			directory, openErr := openOwnedDownloadDirectory(parent, out, intent, tx)
			if directory != nil {
				openErr = errors.Join(openErr, directory.Close())
			}
			return openErr
		})
	}
	if err = open(); err != nil {
		t.Fatalf("recording the download owner = %v", err)
	}
	if err = os.Chmod(filepath.Join(out, id), 0o750); err != nil {
		t.Fatal(err)
	}
	prooffixture.AssertExternalFault(t, store, id, prooffixture.NotPrivate, open)
}
