package transferfixture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func SentOrigin(t *testing.T) (*taskdir.Store, string) {
	t.Helper()
	ctx := transferbudget.Context(t)
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	id := strings.Repeat("a", 32)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input"), []byte("frozen bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	intent := Intent(t, store, store, id, manifest)
	reference, err := remote.OpenReference(ctx, store, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = reference.SaveIntent(ctx, intent, []byte("brief")); err != nil {
		t.Fatal(err)
	}
	if err = reference.Close(); err != nil {
		t.Fatal(err)
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := store.OpenRemoteReferenceContext(ctx, id, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = journal.PutContext(ctx, "send-intent.json", remote.SendIntent{IntentSHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	if err = journal.Close(); err != nil {
		t.Fatal(err)
	}
	return store, id
}
