package pueue

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	goRuntime "runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"golang.org/x/sys/unix"
)

type privateAdmissionRuntimeFixture struct {
	root, base string
	runtime    supervisorref.SupervisorRef
}

// Canonical Store, bootstrap lock and typed historical records only: this
// fixture never constructs a process, private client or native Start grant.
func newPrivateAdmissionRuntimeFixture(t *testing.T) privateAdmissionRuntimeFixture {
	t.Helper()
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	if err := WithBootstrapLockContext(t.Context(), store.Root, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	f := privateAdmissionRuntimeFixture{root: store.Root, base: filepath.Join(store.Root, privatepath.SupervisorDirectory), runtime: rootfixture.AdmissionBinding(store.Root)}
	writePrivateAdmissionRuntimeRecord(t, identityrecord.BindingPath(f.root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: f.runtime})
	writePrivateAdmissionRuntimeRecord(t, identityrecord.DaemonPath(f.base), migration.ForBinding(f.runtime))
	if binding, found, err := bindingrecord.Read(f.root); err != nil || !found || binding != f.runtime {
		t.Fatalf("canonical fixture publication: found=%t err=%v", found, err)
	}
	return f
}

func writePrivateAdmissionRuntimeRecord[T identityrecord.Binding | migration.DaemonIdentity | bootstraprecord.Record | identityrecord.Publication | recoverybinding.Record](t *testing.T, path string, record T) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	fixturefiles.WriteBytes(t, path, data)
}

func TestCheckPrivateAdmissionRuntimeCanonicalStoreDecisionsAreReadOnly(t *testing.T) {
	for _, name := range []string{"exact", "different client", "alias", "alias read error", "migration error", "daemon path", "logical identity", "unsettled", "missing publication", "missing identity"} {
		t.Run(name, func(t *testing.T) {
			f := newPrivateAdmissionRuntimeFixture(t)
			selected, refused := preparePrivateAdmissionRuntimeDecision(t, f, name)
			before := fixturefiles.Tree(t, f.root)
			err := CheckPrivateAdmissionRuntime(t.Context(), f.root, selected)
			if refused {
				if !errors.Is(err, ErrPrivateSupervisorSubmissionIncomplete) {
					t.Fatalf("known mismatch did not refuse: %v", err)
				}
			} else if err != nil {
				t.Fatalf("preflight lost supported pass-through: %v", err)
			}
			if !maps.Equal(before, fixturefiles.Tree(t, f.root)) {
				t.Fatal("preflight changed canonical state")
			}
		})
	}
}

func preparePrivateAdmissionRuntimeDecision(t *testing.T, f privateAdmissionRuntimeFixture, name string) (supervisorref.SupervisorRef, bool) {
	t.Helper()
	runtime := f.runtime
	switch name {
	case "different client":
		runtime.ClientExecutable = "/other/pueue"
	case "alias":
		return privateAdmissionRuntimeAlias(t, f), false
	case "alias read error":
		fixturefiles.WriteBytes(t, recoverybinding.RecordPath(f.root), []byte("malformed alias owned by retirement"))
	case "migration error":
		fixturefiles.WriteBytes(t, migrationjournal.Path(f.base), []byte("malformed migration owned by recovery"))
	case "daemon path":
		runtime.DaemonExecutable = "/other/pueued"
		return runtime, false
	case "logical identity":
		runtime.ConfigDigest = taskdigest.ComputeSHA256([]byte("other config"))
		return runtime, true
	case "unsettled":
		writePrivateAdmissionRuntimeRecord(t, bootstraprecord.Path(f.root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
	case "missing publication":
		fixturefiles.Remove(t, identityrecord.BindingPath(f.root))
	case "missing identity":
		fixturefiles.Remove(t, identityrecord.DaemonPath(f.base))
	}
	return runtime, false
}

func privateAdmissionRuntimeAlias(t *testing.T, f privateAdmissionRuntimeFixture) supervisorref.SupervisorRef {
	t.Helper()
	data := []byte(configfixture.ConfigYAML(f.base))
	resolution := pathcontext.Context{OS: goRuntime.GOOS, Home: filepath.Dir(f.root), Username: "fixture"}
	resolved, err := configpath.Private(data, f.base, resolution)
	if err != nil {
		t.Fatal(err)
	}
	binding := f.runtime
	binding.ConfigDigest = taskdigest.ComputeSHA256(data)
	binding.ResolvedConfigSHA256, err = resolved.Digest()
	if err != nil {
		t.Fatal(err)
	}
	binding.Endpoint = resolved.Endpoint()
	fixturefiles.WriteBytes(t, binding.ConfigPath, data)
	fixturefiles.WriteBytes(t, recoverybinding.ConfigPath(f.root), data)
	writePrivateAdmissionRuntimeRecord(t, identityrecord.BindingPath(f.root), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: binding})
	writePrivateAdmissionRuntimeRecord(t, identityrecord.DaemonPath(f.base), migration.ForBinding(binding))
	writePrivateAdmissionRuntimeRecord(t, recoverybinding.RecordPath(f.root), recoverybinding.Record{SchemaVersion: task.SchemaVersion, Supervisor: binding, ConfigPath: recoverybinding.ConfigPath(f.root), ConfigSHA256: binding.ConfigDigest})
	alias, found, err := recoveryconfig.ReadAlias(f.root)
	if err != nil || !found || !alias.Matches(binding) {
		t.Fatalf("canonical same-active alias fixture: found=%t err=%v", found, err)
	}
	return binding
}

func TestCheckPrivateAdmissionRuntimeKeepsRequiredReadFaults(t *testing.T) {
	for _, record := range []string{"publication", "identity", "unsettled identity", "transition", "identity publication"} {
		t.Run(record, func(t *testing.T) {
			f := newPrivateAdmissionRuntimeFixture(t)
			path := map[string]string{"publication": identityrecord.BindingPath(f.root), "identity": identityrecord.DaemonPath(f.base), "unsettled identity": identityrecord.DaemonPath(f.base), "transition": bootstraprecord.Path(f.root), "identity publication": identityrecord.PublicationPath(f.root)}[record]
			if record == "unsettled identity" {
				writePrivateAdmissionRuntimeRecord(t, bootstraprecord.Path(f.root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
			}
			fixturefiles.Remove(t, path)
			if err := os.Symlink(path, path); err != nil {
				t.Fatal(err)
			}
			err := CheckPrivateAdmissionRuntime(t.Context(), f.root, f.runtime)
			if !errors.Is(err, unix.ELOOP) || errors.Is(err, ErrPrivateSupervisorSubmissionIncomplete) {
				t.Fatalf("required read fault became mismatch/pass: %v", err)
			}
		})
	}
}

func TestCheckPrivateAdmissionRuntimeUnsettledCannotMaskIdentityPublicationReadFault(t *testing.T) {
	f := newPrivateAdmissionRuntimeFixture(t)
	writePrivateAdmissionRuntimeRecord(t, bootstraprecord.Path(f.root), bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
	path := identityrecord.PublicationPath(f.root)
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	facts, err := generationfacts.Load(f.root)
	if err != nil || facts.TransitionErr != nil || facts.Settled {
		t.Fatalf("fixture changed legacy transition projection: %v", err)
	}
	if ready, readyErr := facts.PublishedReady(f.runtime); ready || readyErr != nil {
		t.Fatalf("legacy predicate ordering changed: ready=%t err=%v", ready, readyErr)
	}
	err = CheckPrivateAdmissionRuntime(t.Context(), f.root, f.runtime)
	if !errors.Is(err, unix.ELOOP) || errors.Is(err, ErrPrivateSupervisorSubmissionIncomplete) {
		t.Fatalf("bootstrap pending hid independent publication IO: %v", err)
	}
}

func TestCheckPrivateAdmissionRuntimeLockAndContextFaultsStayFaults(t *testing.T) {
	f := newPrivateAdmissionRuntimeFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{nil, ctx} {
		if err := CheckPrivateAdmissionRuntime(ctx, f.root, f.runtime); !errors.Is(err, context.Canceled) {
			t.Fatalf("invalid context became mismatch/pass: %v", err)
		}
	}
	var held *bootstrapLock
	t.Cleanup(func() {
		if err := closeBootstrapLock(held); err != nil {
			t.Error(err)
		}
	})
	var err error
	held, err = acquireBootstrapLock(t.Context(), filepath.Join(f.base, "bootstrap.lock"))
	if err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	err = CheckPrivateAdmissionRuntime(bounded, f.root, f.runtime)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrPrivateSupervisorSubmissionIncomplete) {
		t.Fatalf("lock contention became mismatch/pass: %v", err)
	}
}

func TestCheckPrivateAdmissionRuntimeMissingLockIsNotPositiveMismatch(t *testing.T) {
	f := newPrivateAdmissionRuntimeFixture(t)
	fixturefiles.Remove(t, filepath.Join(f.base, "bootstrap.lock"))
	err := CheckPrivateAdmissionRuntime(t.Context(), f.root, f.runtime)
	if !errors.Is(err, ErrPrivateSupervisorNotInitialized) || errors.Is(err, ErrPrivateSupervisorSubmissionIncomplete) {
		t.Fatalf("missing generation lock became pass/mismatch: %v", err)
	}
}
