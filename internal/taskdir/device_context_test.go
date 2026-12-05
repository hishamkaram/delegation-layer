package taskdir

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestDeviceContextActivationPreservesExistingRootAndRecords(t *testing.T) {
	store := testStore(t)
	request, meta, brief := preparedInput(t, store)
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	must(t, err)
	must(t, directory.Close())
	before, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	must(t, err)
	token, err := store.RootTokenContext(t.Context())
	must(t, err)
	rootBefore, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	must(t, err)
	if err = store.EnableWorkspaceConnectorContext(t.Context(), false, false, true); err == nil {
		t.Fatal("device feature activated without explicit cutover")
	}
	rootAfter, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	must(t, err)
	if !bytes.Equal(rootBefore, rootAfter) {
		t.Fatal("failed cutover mutated root")
	}
	must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	afterToken, err := store.RootTokenContext(t.Context())
	must(t, err)
	if afterToken != token {
		t.Fatal("activation changed root identity")
	}
	after, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("activation rewrote frozen task")
	}
	features, err := store.ConnectorFeaturesContext(t.Context())
	must(t, err)
	if !slices.Contains(features, task.DevicePathContextFeature) {
		t.Fatal("device feature was not durably activated")
	}
}

func TestDeviceByteCwdPreparationReloadAndNativeProcess(t *testing.T) {
	store := testStore(t)
	path := filepath.Join(t.TempDir(), "cwd\xff")
	if err := os.Mkdir(path, 0o700); err != nil {
		if !errors.Is(err, syscall.EILSEQ) {
			t.Fatal(err)
		}
		// Creation and lookup can report different causes for an illegal name.
		// Match Native's refusal to this filesystem's independent lookup result.
		_, lookupErr := os.Lstat(path)
		var expected error = syscall.EILSEQ
		if errors.Is(lookupErr, os.ErrNotExist) {
			expected = os.ErrNotExist
		} else if !errors.Is(lookupErr, syscall.EILSEQ) {
			t.Fatalf("unexpected byte-name lookup result: %v", lookupErr)
		}
		assertDeviceCwdOSRefusal(t, store, path, expected)
		t.Log("filesystem rejected byte-name creation with EILSEQ; Native refused the cwd without mutation")
		return
	}
	t.Log("filesystem accepted the byte cwd; checking preparation, reload and native process cwd")
	canonical, err := filepath.EvalSymlinks(path)
	must(t, err)
	identity, err := ObservePathProjectContext(t.Context(), canonical)
	must(t, err)
	if identity.Kind != task.BytePathDirectoryBinding {
		t.Fatal("byte path lacks versioned identity")
	}
	project, err := ProjectToken(identity)
	must(t, err)
	wire, err := base64.RawURLEncoding.Strict().DecodeString(project)
	must(t, err)
	want := `{"version":3,"project":{"path_base64":"` + base64.StdEncoding.EncodeToString([]byte(canonical)) + `"}}` + "\n"
	if string(wire) != want {
		t.Fatalf("wrong token bytes: %s", wire)
	}
	root, err := store.RootTokenContext(t.Context())
	must(t, err)
	if _, err = store.RequireDevicePathConnectorContext(t.Context(), root, project, canonical); !errors.Is(err, ErrConnectorDisabled) {
		t.Fatal("device scope bypassed missing persisted feature", err)
	}
	request, meta, brief := preparedInput(t, store)
	request.CanonicalCwd = canonical
	if _, err = store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta); !errors.Is(err, task.ErrUnsupportedSchema) {
		t.Fatal("ordinary byte task bypassed explicit context", err)
	}
	request.ConnectorContext = &task.ConnectorContext{RootToken: root, Project: identity, DevicePath: &task.DevicePathConstraint{Version: 1}}
	if _, err = store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta); !errors.Is(err, ErrConnectorDisabled) {
		t.Fatal("new byte task bypassed persisted root feature", err)
	}
	must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, project, canonical)
	must(t, err)
	request.CanonicalCwd, request.ConnectorContext = canonical, binding
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	must(t, err)
	assertDeviceCwdReloadAndNativeProcess(t, store, directory, canonical)
}

func TestDeviceUnicodeCwdPreparationReloadAndNativeProcess(t *testing.T) {
	store := testStore(t)
	path := filepath.Join(t.TempDir(), "cwd-東京-λ")
	must(t, os.Mkdir(path, 0o700))
	canonical, err := filepath.EvalSymlinks(path)
	must(t, err)
	identity, err := ObservePathProjectContext(t.Context(), canonical)
	must(t, err)
	if identity.Kind != task.PathDirectoryBinding || identity.Path != canonical {
		t.Fatal("Unicode cwd lacks its exact text path identity")
	}
	project, err := ProjectToken(identity)
	must(t, err)
	wire, err := base64.RawURLEncoding.Strict().DecodeString(project)
	must(t, err)
	text, err := json.Marshal(canonical)
	must(t, err)
	want := `{"version":2,"project":{"path":` + string(text) + "}}\n"
	if string(wire) != want {
		t.Fatalf("wrong Unicode token bytes: %s", wire)
	}
	must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	root, err := store.RootTokenContext(t.Context())
	must(t, err)
	binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, project, canonical)
	must(t, err)
	request, meta, brief := preparedInput(t, store)
	request.CanonicalCwd, request.ConnectorContext = canonical, binding
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	must(t, err)
	assertDeviceCwdReloadAndNativeProcess(t, store, directory, canonical)
}

func TestDeviceContextRejectsFileCwdWithoutMutation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	must(t, os.WriteFile(file, []byte("ordinary file"), 0o600))
	path := filepath.Join(file, "cwd")
	if _, err := os.Lstat(path); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("fixture OS lookup = %v; want ENOTDIR", err)
	}
	assertDeviceCwdOSRefusal(t, testStore(t), path, syscall.ENOTDIR)
}

func assertDeviceCwdOSRefusal(t *testing.T, store *Store, path string, expected error) {
	t.Helper()
	must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	root, err := store.RootTokenContext(t.Context())
	must(t, err)
	before := snapshotTree(t, store.Root)
	idsBefore, err := store.TaskIDs(t.Context())
	must(t, err)
	identity, err := ObservePathProjectContext(t.Context(), path)
	if !errors.Is(err, expected) || identity != (task.DirectoryIdentity{}) {
		t.Fatalf("unusable cwd observation = %+v, %v; want no identity and %v", identity, err, expected)
	}
	kind := task.PathDirectoryBinding
	if !utf8.ValidString(path) {
		kind = task.BytePathDirectoryBinding
	}
	project, err := ProjectToken(task.DirectoryIdentity{Kind: kind, Path: path})
	must(t, err)
	binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, project, path)
	if !errors.Is(err, expected) || binding != nil {
		t.Fatalf("unusable cwd preparation = %+v, %v; want no context and %v", binding, err, expected)
	}
	idsAfter, err := store.TaskIDs(t.Context())
	must(t, err)
	if !slices.Equal(idsBefore, idsAfter) || !reflect.DeepEqual(before, snapshotTree(t, store.Root)) {
		t.Fatal("refused cwd changed the Native store or task inventory")
	}
}

func assertDeviceCwdReloadAndNativeProcess(t *testing.T, store *Store, directory *TaskDir, canonical string) {
	t.Helper()
	t.Cleanup(func() { must(t, directory.Close()) })
	data, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	must(t, err)
	var restored task.TaskRecord
	must(t, task.DecodeStrict(data, &restored))
	if restored.CanonicalCwd != canonical || restored.ConnectorContext.Project.Path != canonical {
		t.Fatal("storage changed path bytes")
	}
	custody, err := store.NewPathProjectCustody(t.Context(), *restored.ConnectorContext)
	must(t, err)
	assertDeviceCwdLaunch(t, custody, canonical)
}

func assertDeviceCwdLaunch(t *testing.T, custody *PathProjectCustody, canonical string) {
	t.Helper()
	must(t, custody.WithProjectDirectory(t.Context(), func(file *os.File, launch task.ProjectLaunchContext) error {
		held, err := file.Stat()
		if err != nil {
			return err
		}
		visible, err := os.Stat(canonical)
		if err != nil {
			return err
		}
		if !os.SameFile(held, visible) || launch.Binding.Project.Path != canonical {
			t.Fatal("launch custody did not hold canonical cwd")
		}
		command := exec.Command("/bin/pwd", "-P")
		command.Dir = canonical
		output, err := command.Output()
		if err != nil {
			return err
		}
		if !bytes.Equal(output, append([]byte(canonical), '\n')) || command.ProcessState == nil || !command.ProcessState.Exited() {
			t.Fatal("native process lost cwd bytes or failed to join")
		}
		return nil
	}))
}

func TestDeviceCwdSymlinkParentUsesNativeDirectoryIdentity(t *testing.T) {
	store := testStore(t)
	must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	root, err := store.RootTokenContext(t.Context())
	must(t, err)
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	want := filepath.Join(base, "target")
	must(t, os.MkdirAll(filepath.Join(want, "child"), 0o700))
	for _, tc := range []struct{ name, target string }{{"relative", "target/child"}, {"absolute", filepath.Join(want, "child")}} {
		t.Run(tc.name, func(t *testing.T) {
			alias := filepath.Join(base, tc.name)
			must(t, os.Symlink(tc.target, alias))
			raw := alias + "/.."
			actual, err := os.Stat(raw)
			must(t, err)
			expected, err := os.Stat(want)
			must(t, err)
			if !os.SameFile(actual, expected) || filepath.Clean(raw) == want {
				t.Fatal("fixture does not distinguish native from lexical parent traversal")
			}
			identity, err := ObservePathProjectContext(t.Context(), raw)
			must(t, err)
			if identity.Path != want {
				t.Fatalf("Native selected %q; OS resolved %q", identity.Path, want)
			}
			token, err := ProjectToken(identity)
			must(t, err)
			binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, token, raw)
			must(t, err)
			custody, err := store.NewPathProjectCustody(t.Context(), *binding)
			must(t, err)
			assertDeviceCwdLaunch(t, custody, want)
		})
	}
}
