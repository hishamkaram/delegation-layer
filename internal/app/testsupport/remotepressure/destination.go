package remotepressure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/remoteintent"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/residentfixture"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Destination struct {
	Store    *taskdir.Store
	Intent   remoteprotocol.Intent
	digest   string
	brief    []byte
	resident residentfixture.Remote
}

func New(t *testing.T) *Destination {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Keep the owner endpoint short, matching the native infrastructure fixtures.
	root, err := os.MkdirTemp(home, ".rr-")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &Destination{}
	t.Cleanup(func() {
		if fixture.resident.Retained() {
			t.Logf("retained unresolved resident root %s", root)
			return
		}
		if removeErr := os.RemoveAll(root); removeErr != nil {
			t.Error(removeErr)
		}
	})
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	identity := remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: root, RootID: store.RootID, RootDevice: pin.Device(), RootInode: pin.Inode()}
	brief := []byte("bounded resource boundary")
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: strings.Repeat("a", 32), TaskID: strings.Repeat("d", 32), Device: "fixture", Executable: "delegate", Destination: identity, Provider: "fixture:preflight", RemoteCwd: t.TempDir(), Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}

	fixture.Store, fixture.Intent, fixture.brief, fixture.digest = store, intent, brief, digest
	return fixture
}

func (d *Destination) Start(t *testing.T, registry func() predicate.Registry, read residentfixture.Read) {
	t.Helper()
	d.resident.Start(t, d.Store, registry, read)
}

func (d *Destination) Reference(t *testing.T, open func(string) (*taskdir.Store, error)) (*remote.Reference, *taskdir.Store) {
	t.Helper()
	store, err := open(filepath.Join(t.TempDir(), "origin"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reference, err := remote.OpenReference(t.Context(), store, d.Intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = reference.SaveIntent(t.Context(), d.Intent, d.brief); err != nil {
		t.Fatal(err)
	}
	return reference, store
}

func Reopen(t *testing.T, store *taskdir.Store, prior *remote.Reference, id string) *remote.Reference {
	t.Helper()
	if err := prior.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := remote.OpenReference(t.Context(), store, id, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	})
	return next
}

// Choose changes the options its origin asks for.
func (d *Destination) Choose(t *testing.T, permission string, interactive bool) {
	t.Helper()
	d.Intent.Config.Permission, d.Intent.Config.Interactive = permission, interactive
	digest, err := intentrecord.Digest(d.Intent)
	if err != nil {
		t.Fatal(err)
	}
	d.digest = digest
}

func (d *Destination) Request(operation remoteprotocol.Operation) remoteprotocol.Request {
	return remoteintent.Request(operation, d.Store.Root, &d.Intent, d.digest, d.brief)
}
