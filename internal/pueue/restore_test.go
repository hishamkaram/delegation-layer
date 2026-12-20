package pueue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/archivefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restorearchive"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type privateRestoreFixture struct {
	root, base, state string
	pin               taskdir.RootPin
	binding           supervisorref.SupervisorRef
	resolution        pathcontext.Context
	bytes             []byte
}

// Typed canonical historical records need no daemon or native actuation grant.
func newPrivateRestoreFixture(t *testing.T, compressed bool) privateRestoreFixture {
	t.Helper()
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	f := privateRestoreFixture{root: store.Root, base: rootfixture.SupervisorDirectory(t, store)}
	var err error
	f.pin, err = store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f.resolution = pathcontext.Context{OS: runtime.GOOS, Home: filepath.Dir(f.root), DataLocalDirectory: filepath.Join(filepath.Dir(f.root), "data-local"), ConfigDirectory: filepath.Join(filepath.Dir(f.root), "config"), Username: "restore-fixture"}
	config, err := managedconfig.ForResolution(f.base, f.resolution, "")
	if err != nil {
		t.Fatal(err)
	}
	if compressed {
		config = strings.Replace(config, "daemon:", "daemon:\n  compress_state_file: true", 1)
	}
	f.binding = testsupport.ValidBinding()
	f.binding.ConfigPath = supervisorroot.ConfigPath(f.root)
	f.binding.ConfigDigest = taskdigest.ComputeSHA256([]byte(config))
	resolved, err := configpath.Private([]byte(config), f.base, f.resolution)
	if err != nil {
		t.Fatal(err)
	}
	f.binding.ResolvedConfigSHA256, err = resolved.Digest()
	if err != nil {
		t.Fatal(err)
	}
	f.binding.Endpoint = resolved.Endpoint()
	pathcontext.SetBinding(&f.binding, f.resolution)
	writePrivateRestoreBytes(t, f.binding.ConfigPath, []byte(config))
	writePrivateRestoreBinding(t, f, f.binding)
	if err = os.Mkdir(filepath.Join(f.base, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.state = filepath.Join(f.base, "data", "state.json")
	f.bytes, err = os.ReadFile("testdata/status-4.0.4-queued.json")
	if err != nil {
		t.Fatal(err)
	}
	if compressed {
		f.state += ".gz"
		f.bytes = archivefixture.Gzip(t, f.bytes)
	}
	writePrivateRestoreBytes(t, f.state, f.bytes)
	return f
}

func writePrivateRestoreBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writePrivateRestoreBinding(t *testing.T, f privateRestoreFixture, binding supervisorref.SupervisorRef) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	writePrivateRestoreBytes(t, identityrecord.BindingPath(f.root), data)
	if read, found, readErr := bindingrecord.Read(f.root); readErr != nil || !found || read != binding {
		t.Fatalf("fixture publication: found=%t err=%v", found, readErr)
	}
}

func observePrivateRestoreFixture(t *testing.T, f privateRestoreFixture) PrivateRestoreObservation {
	t.Helper()
	got, err := ObservePrivateRestore(t.Context(), f.pin, f.binding, pathcontext.Context{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func requirePrivateRestoreFault(t *testing.T, f privateRestoreFixture, want error) {
	t.Helper()
	got, err := ObservePrivateRestore(t.Context(), f.pin, f.binding, pathcontext.Context{})
	if !errors.Is(err, want) || got.Presence() != 0 || got.Source() != (restorearchive.Source{}) || len(got.Snapshot().Jobs) != 0 || len(got.Snapshot().Groups) != 0 {
		t.Fatalf("fault selected restore: presence=%v err=%v, want %v", got.Presence(), err, want)
	}
}

func TestObservePrivateRestoreReadsOnlySelectedFileWithoutWrites(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "gzip"}[compressed], func(t *testing.T) {
			f := newPrivateRestoreFixture(t, compressed)
			alternate := filepath.Join(f.base, "data", "state.json.gz")
			if compressed {
				alternate = filepath.Join(f.base, "data", "state.json")
			}
			writePrivateRestoreBytes(t, alternate, []byte("invalid unselected bytes"))
			writePrivateRestoreBytes(t, alternate+".partial", nil)
			if err := os.Chmod(f.state, 0o664); err != nil {
				t.Fatal(err)
			}
			before := fixturefiles.Tree(t, f.root)
			got := observePrivateRestoreFixture(t, f)
			jobs := got.Snapshot().Jobs
			if got.Presence() != PrivateRestorePresent || got.Source() == (restorearchive.Source{}) || len(jobs) != 1 || jobs[0].State != protocol.StateQueued || jobs[0].Label == nil || *jobs[0].Label != "fixture:queued" {
				t.Fatalf("selected native state misread: %+v", jobs)
			}
			*jobs[0].Label = "changed"
			if *got.Snapshot().Jobs[0].Label != "fixture:queued" {
				t.Fatal("snapshot accessor leaked mutable label")
			}
			groups := got.Snapshot().Groups
			delete(groups, "default")
			if got.Snapshot().Groups["default"].ParallelTasks != 1 {
				t.Fatal("snapshot accessor leaked mutable groups")
			}
			if !maps.Equal(before, fixturefiles.Tree(t, f.root)) {
				t.Fatal("restore observation wrote state")
			}
		})
	}
}

func TestObservePrivateRestoreRequiresFullPublishedGeneration(t *testing.T) {
	f := newPrivateRestoreFixture(t, false)
	for _, change := range []string{"client", "daemon", "missing publication", "malformed publication"} {
		t.Run(change, func(t *testing.T) {
			selected := f.binding
			switch change {
			case "client":
				selected.ClientExecutable += "-different"
			case "daemon":
				selected.DaemonExecutable = "/bin/sh"
			case "missing publication":
				if err := os.Remove(identityrecord.BindingPath(f.root)); err != nil {
					t.Fatal(err)
				}
			case "malformed publication":
				writePrivateRestoreBytes(t, identityrecord.BindingPath(f.root), []byte("{"))
			}
			got, err := ObservePrivateRestore(t.Context(), f.pin, selected, f.resolution)
			if !errors.Is(err, protocol.ErrBinding) || got.Presence() != 0 {
				t.Fatalf("non-active generation selected: presence=%v err=%v", got.Presence(), err)
			}
			writePrivateRestoreBinding(t, f, f.binding)
		})
	}
}

func TestObservePrivateRestoreMissingIsOnlySelectedLeafOrData(t *testing.T) {
	for _, missing := range []string{"leaf", "data", "config", "base", "root metadata"} {
		t.Run(missing, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, false)
			path := map[string]string{"leaf": f.state, "data": filepath.Dir(f.state), "config": f.binding.ConfigPath, "base": f.base, "root metadata": filepath.Join(f.root, "root.json")}[missing]
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			got, err := ObservePrivateRestore(t.Context(), f.pin, f.binding, f.resolution)
			if missing == "leaf" || missing == "data" {
				if err != nil || got.Presence() != PrivateRestoreMissing || got.Source() != (restorearchive.Source{}) {
					t.Fatalf("confirmed native absence: presence=%v err=%v", got.Presence(), err)
				}
			} else if err == nil || got.Presence() != 0 {
				t.Fatalf("missing ancestry became native absence: presence=%v err=%v", got.Presence(), err)
			}
		})
	}
}

func TestObservePrivateRestorePartialAlwaysRefuses(t *testing.T) {
	for _, missing := range []bool{false, true} {
		for _, kind := range []string{"regular", "symlink", "directory"} {
			t.Run(kind+map[bool]string{false: " present", true: " missing"}[missing], func(t *testing.T) {
				f := newPrivateRestoreFixture(t, false)
				if missing {
					if err := os.Remove(f.state); err != nil {
						t.Fatal(err)
					}
				}
				path := f.state + ".partial"
				var err error
				switch kind {
				case "regular":
					writePrivateRestoreBytes(t, path, nil)
				case "symlink":
					err = os.Symlink("unavailable", path)
				case "directory":
					err = os.Mkdir(path, 0o700)
				}
				if err != nil {
					t.Fatal(err)
				}
				requirePrivateRestoreFault(t, f, protocol.ErrPrivateRestorePartial)
			})
		}
	}
}

func TestObservePrivateRestoreRejectsUnsafeNativeLeaf(t *testing.T) {
	for _, kind := range []string{"executable", "hardlink", "symlink", "directory", "public data", "public config"} {
		t.Run(kind, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, false)
			var err error
			switch kind {
			case "executable":
				err = os.Chmod(f.state, 0o700)
			case "hardlink":
				err = os.Link(f.state, f.state+"-link")
			case "symlink", "directory":
				if err = os.Remove(f.state); err != nil {
					t.Fatal(err)
				}
				if kind == "symlink" {
					err = os.Symlink(f.binding.ConfigPath, f.state)
				} else {
					err = os.Mkdir(f.state, 0o700)
				}
			case "public data":
				err = os.Chmod(filepath.Dir(f.state), 0o755)
			case "public config":
				err = os.Chmod(f.binding.ConfigPath, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
			requirePrivateRestoreFault(t, f, protocol.ErrPrivateRestoreLayout)
		})
	}
}

func TestObservePrivateRestoreResolutionNeverUsesAmbient(t *testing.T) {
	f := newPrivateRestoreFixture(t, false)
	t.Setenv("HOME", "/unrelated")
	t.Setenv("XDG_RUNTIME_DIR", "/foreign-runtime")
	observePrivateRestoreFixture(t, f)
	conflict := f.resolution
	conflict.Home = "/conflicting"
	if got, err := ObservePrivateRestore(t.Context(), f.pin, f.binding, conflict); !errors.Is(err, protocol.ErrBinding) || got.Presence() != 0 {
		t.Fatalf("resolution conflict ignored: %v", err)
	}
	legacy := f.binding
	legacy.ResolutionOS = ""
	legacy.ResolutionHome = ""
	legacy.ResolutionDataLocal = ""
	legacy.ResolutionConfig = ""
	legacy.ResolutionUsername = ""
	writePrivateRestoreBinding(t, f, legacy)
	got, err := ObservePrivateRestore(t.Context(), f.pin, legacy, f.resolution)
	if err != nil || got.Presence() != PrivateRestorePresent {
		t.Fatalf("explicit legacy resolution: %v", err)
	}
}

func TestObservePrivateRestoreCancellationHasNoSelection(t *testing.T) {
	f := newPrivateRestoreFixture(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{nil, ctx} {
		got, err := ObservePrivateRestore(ctx, f.pin, f.binding, f.resolution)
		if err == nil || got.Presence() != 0 {
			t.Fatalf("invalid context selected restore: %v", err)
		}
	}
}

func TestObservePrivateRestoreChecksExactConfigIdentityAndData(t *testing.T) {
	for _, changed := range []string{"raw digest", "resolved digest", "endpoint", "nested data", "missing resolved digest"} {
		t.Run(changed, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, false)
			switch changed {
			case "raw digest":
				f.binding.ConfigDigest = taskdigest.ComputeSHA256([]byte("different config"))
			case "resolved digest":
				f.binding.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("different resolution"))
			case "endpoint":
				f.binding.Endpoint = "unix:" + filepath.Join(f.base, "other.sock")
			case "missing resolved digest":
				// This legacy ref remains invalid for the selected-byte census.
				f.binding.ResolvedConfigSHA256 = ""
			case "nested data":
				f = privateRestoreNestedDataFixture(t, f)
			}
			if changed == "missing resolved digest" {
				data, err := controlrecord.MarshalCanonical(identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: f.binding})
				if err != nil {
					t.Fatal(err)
				}
				writePrivateRestoreBytes(t, identityrecord.BindingPath(f.root), data)
			} else {
				writePrivateRestoreBinding(t, f, f.binding)
			}
			requirePrivateRestoreFault(t, f, protocol.ErrBinding)
		})
	}
}

func privateRestoreNestedDataFixture(t *testing.T, f privateRestoreFixture) privateRestoreFixture {
	t.Helper()
	data, err := os.ReadFile(f.binding.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), filepath.Join(f.base, "data"), filepath.Join(f.base, "nested", "data"), 1))
	writePrivateRestoreBytes(t, f.binding.ConfigPath, data)
	f.binding.ConfigDigest = taskdigest.ComputeSHA256(data)
	resolved, err := configpath.Private(data, f.base, f.resolution)
	if err != nil {
		t.Fatal(err)
	}
	f.binding.ResolvedConfigSHA256, err = resolved.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestObservePrivateRestoreRejectsSymlinkedAncestry(t *testing.T) {
	for _, changed := range []string{"config", "base", "data", "root"} {
		t.Run(changed, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, false)
			path := map[string]string{"config": f.binding.ConfigPath, "base": f.base, "data": filepath.Dir(f.state), "root": f.root}[changed]
			target := path + "-real"
			if err := os.Rename(path, target); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Remove(path); err != nil {
					t.Error(err)
				}
				if err := os.Rename(target, path); err != nil {
					t.Error(err)
				}
			})
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			got, err := ObservePrivateRestore(t.Context(), f.pin, f.binding, f.resolution)
			if err == nil || got.Presence() != 0 {
				t.Fatal("symlinked ancestry became selected restore")
			}
		})
	}
}

func privateRestoreUnknownStateBytes(t *testing.T, data []byte, state string) []byte {
	t.Helper()
	var document struct {
		Tasks  map[string]map[string]json.RawMessage `json:"tasks"`
		Groups json.RawMessage                       `json:"groups"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	document.Tasks["0"]["status"] = json.RawMessage(state)
	result, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func openPrivateRestoreFixture(t *testing.T, f privateRestoreFixture) *restorearchive.Archive {
	t.Helper()
	files, err := restorearchive.Open(t.Context(), f.pin, f.binding, f.resolution)
	t.Cleanup(func() {
		if closeErr := files.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return &files
}

func TestPrivateRestoreRetainsWholeAncestryAndConfig(t *testing.T) {
	for _, changed := range []string{"root", "base", "data", "config", "config bytes", "state", "state bytes", "partial"} {
		t.Run(changed, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, false)
			files := openPrivateRestoreFixture(t, f)
			mutatePrivateRestoreFixture(t, f, changed)
			if err := files.Revalidate(t.Context()); err == nil {
				t.Fatal("changed held/named source was accepted")
			}
		})
	}
}

func mutatePrivateRestoreFixture(t *testing.T, f privateRestoreFixture, changed string) {
	t.Helper()
	switch changed {
	case "config bytes":
		writePrivateRestoreBytes(t, f.binding.ConfigPath, []byte("different config"))
	case "state bytes":
		writePrivateRestoreBytes(t, f.state, []byte(`{"tasks":{},"groups":{}}`))
	case "partial":
		writePrivateRestoreBytes(t, f.state+".partial", nil)
	default:
		path := map[string]string{"root": f.root, "base": f.base, "data": filepath.Dir(f.state), "config": f.binding.ConfigPath, "state": f.state}[changed]
		moved := path + "-held"
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		// No actors exist. Restore the rooted Store's name before its cleanup.
		t.Cleanup(func() {
			if err := os.RemoveAll(path); err != nil {
				t.Error(err)
			}
			if err := os.Rename(moved, path); err != nil {
				t.Error(err)
			}
		})
		if changed == "root" || changed == "base" || changed == "data" {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		} else {
			writePrivateRestoreBytes(t, path, f.bytes)
		}
	}
}

func TestPrivateRestoreMissingIsRecheckedIncludingPartial(t *testing.T) {
	for _, changed := range []string{"data appears", "leaf appears", "partial appears"} {
		t.Run(changed, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, false)
			path := f.state
			if changed == "data appears" {
				path = filepath.Dir(path)
			}
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			files := openPrivateRestoreFixture(t, f)
			switch changed {
			case "data appears":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "leaf appears":
				writePrivateRestoreBytes(t, path, f.bytes)
			case "partial appears":
				writePrivateRestoreBytes(t, path+".partial", nil)
			}
			if err := files.Revalidate(t.Context()); err == nil {
				t.Fatal("absence was not revalidated")
			}
		})
	}
}

func TestPrivateRestoreGenerationIsRecheckedAfterRead(t *testing.T) {
	f := newPrivateRestoreFixture(t, false)
	files := openPrivateRestoreFixture(t, f)
	if _, _, present, err := files.Read(t.Context(), f.binding.ObservedVersion); err != nil || !present {
		t.Fatalf("restore read present=%t: %v", present, err)
	}
	changed := f.binding
	changed.ConfigDigest = taskdigest.ComputeSHA256([]byte("new config generation"))
	writePrivateRestoreBinding(t, f, changed)
	if err := checkPrivateRestoreGeneration(t.Context(), f.pin, f.binding); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("replacement publication: %v", err)
	}
}

func TestObservePrivateRestoreRejectsCorruptSelectedBytes(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		for _, corruption := range []string{"empty", "truncated", "duplicate keys", "trailing JSON"} {
			t.Run(map[bool]string{false: "json ", true: "gzip "}[compressed]+corruption, func(t *testing.T) {
				f := newPrivateRestoreFixture(t, compressed)
				data := []byte(`{"tasks":{},"groups":{}}`)
				switch corruption {
				case "empty":
					data = nil
				case "truncated":
					data = []byte(`{"tasks":{`)
				case "duplicate keys":
					data = []byte(`{"tasks":{},"tasks":{},"groups":{}}`)
				case "trailing JSON":
					data = append(data, []byte(` {}`)...)
				}
				if compressed {
					data = archivefixture.Gzip(t, data)
				}
				writePrivateRestoreBytes(t, f.state, data)
				requirePrivateRestoreFault(t, f, protocol.ErrPrivateRestoreCorrupt)
			})
		}
	}
}

func TestObservePrivateRestoreGzipRequiresOneCompleteMember(t *testing.T) {
	for _, corruption := range []string{"zero bytes", "header", "CRC", "length", "truncated footer", "concatenated", "trailing bytes"} {
		t.Run(corruption, func(t *testing.T) {
			f := newPrivateRestoreFixture(t, true)
			data := bytes.Clone(f.bytes)
			switch corruption {
			case "zero bytes":
				data = nil
			case "header":
				data[0] ^= 0xff
			case "CRC":
				data[len(data)-8] ^= 1
			case "length":
				data[len(data)-4] ^= 1
			case "truncated footer":
				data = data[:len(data)-1]
			case "concatenated":
				data = append(data, archivefixture.Gzip(t, []byte(" "))...)
			case "trailing bytes":
				data = append(data, ' ')
			}
			writePrivateRestoreBytes(t, f.state, data)
			requirePrivateRestoreFault(t, f, protocol.ErrPrivateRestoreCorrupt)
		})
	}
}

func TestPrivateRestoreStreamRetainsUnknownNativeStates(t *testing.T) {
	for _, state := range []string{`{"Locked":{"previous_status":{"Queued":{"enqueued_at":"2026-09-13T20:00:00Z"}}}}`, `{"Stashed":{"enqueue_at":"2026-09-13T20:00:00Z"}}`} {
		f := newPrivateRestoreFixture(t, false)
		data, err := os.ReadFile("testdata/status-4.0.4-queued.json")
		if err != nil {
			t.Fatal(err)
		}
		// The real schema fixture's status is replaced as a typed JSON value.
		record := privateRestoreUnknownStateBytes(t, data, state)
		writePrivateRestoreBytes(t, f.state, record)
		got := observePrivateRestoreFixture(t, f)
		if got.Snapshot().Jobs[0].State != protocol.StateUnknown {
			t.Fatal("raw restore state was rewritten as a known completion")
		}
	}
}
