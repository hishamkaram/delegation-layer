package devicepath_test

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

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func TestDeviceContextActivationPreservesExistingRootAndRecords(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	request, meta, brief := taskfixture.Input(t, store.RootID)
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	testassert.Must(t, directory.Close())
	before, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	token, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	rootBefore, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	if err = store.EnableWorkspaceConnectorContext(t.Context(), false, false, true); err == nil {
		t.Fatal("device feature activated without explicit cutover")
	}
	rootAfter, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	if !bytes.Equal(rootBefore, rootAfter) {
		t.Fatal("failed cutover mutated root")
	}
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	afterToken, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if afterToken != token {
		t.Fatal("activation changed root identity")
	}
	after, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("activation rewrote frozen task")
	}
	features, err := store.ConnectorFeaturesContext(t.Context())
	testassert.Must(t, err)
	if !slices.Contains(features, rootfeature.DevicePathContextFeature) {
		t.Fatal("device feature was not durably activated")
	}
}

func TestDeviceByteCwdPreparationReloadAndNativeProcess(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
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
	testassert.Must(t, err)
	identity, err := projectdir.ObservePath(t.Context(), canonical)
	testassert.Must(t, err)
	if identity.Kind != taskdirectory.BytePathDirectoryBinding {
		t.Fatal("byte path lacks versioned identity")
	}
	project, err := projecttoken.Encode(identity)
	testassert.Must(t, err)
	wire, err := base64.RawURLEncoding.Strict().DecodeString(project)
	testassert.Must(t, err)
	want := `{"version":3,"project":{"path_base64":"` + base64.StdEncoding.EncodeToString([]byte(canonical)) + `"}}` + "\n"
	if string(wire) != want {
		t.Fatalf("wrong token bytes: %s", wire)
	}
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if _, err = store.RequireDevicePathConnectorContext(t.Context(), root, project, canonical); !errors.Is(err, taskdir.ErrConnectorDisabled) {
		t.Fatal("device scope bypassed missing persisted feature", err)
	}
	request, meta, brief := taskfixture.Input(t, store.RootID)
	request.CanonicalCwd = canonical
	if _, err = store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta); !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatal("ordinary byte task bypassed explicit context", err)
	}
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: identity, DevicePath: &taskconnector.DevicePathConstraint{Version: 1}}
	if _, err = store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta); !errors.Is(err, taskdir.ErrConnectorDisabled) {
		t.Fatal("new byte task bypassed persisted root feature", err)
	}
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, project, canonical)
	testassert.Must(t, err)
	request.CanonicalCwd, request.ConnectorContext = canonical, binding
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	assertDeviceCwdReloadAndNativeProcess(t, store, directory, canonical)
}

func TestDeviceUnicodeCwdPreparationReloadAndNativeProcess(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	path := filepath.Join(t.TempDir(), "cwd-東京-λ")
	testassert.Must(t, os.Mkdir(path, 0o700))
	canonical, err := filepath.EvalSymlinks(path)
	testassert.Must(t, err)
	identity, err := projectdir.ObservePath(t.Context(), canonical)
	testassert.Must(t, err)
	if identity.Kind != taskdirectory.PathDirectoryBinding || identity.Path != canonical {
		t.Fatal("Unicode cwd lacks its exact text path identity")
	}
	project, err := projecttoken.Encode(identity)
	testassert.Must(t, err)
	wire, err := base64.RawURLEncoding.Strict().DecodeString(project)
	testassert.Must(t, err)
	text, err := json.Marshal(canonical)
	testassert.Must(t, err)
	want := `{"version":2,"project":{"path":` + string(text) + "}}\n"
	if string(wire) != want {
		t.Fatalf("wrong Unicode token bytes: %s", wire)
	}
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, project, canonical)
	testassert.Must(t, err)
	request, meta, brief := taskfixture.Input(t, store.RootID)
	request.CanonicalCwd, request.ConnectorContext = canonical, binding
	directory, err := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	assertDeviceCwdReloadAndNativeProcess(t, store, directory, canonical)
}

func TestDeviceContextRejectsFileCwdWithoutMutation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	testassert.Must(t, os.WriteFile(file, []byte("ordinary file"), 0o600))
	path := filepath.Join(file, "cwd")
	if _, err := os.Lstat(path); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("fixture OS lookup = %v; want ENOTDIR", err)
	}
	assertDeviceCwdOSRefusal(t, storefixture.Open(t, taskdir.InitStore), path, syscall.ENOTDIR)
}

func assertDeviceCwdOSRefusal(t *testing.T, store *taskdir.Store, path string, expected error) {
	t.Helper()
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	before := testfiles.Snapshot(t, store.Root)
	idsBefore, err := store.TaskIDs(t.Context())
	testassert.Must(t, err)
	identity, err := projectdir.ObservePath(t.Context(), path)
	if !errors.Is(err, expected) || identity != (taskdirectory.DirectoryIdentity{}) {
		t.Fatalf("unusable cwd observation = %+v, %v; want no identity and %v", identity, err, expected)
	}
	kind := taskdirectory.PathDirectoryBinding
	if !utf8.ValidString(path) {
		kind = taskdirectory.BytePathDirectoryBinding
	}
	project, err := projecttoken.Encode(taskdirectory.DirectoryIdentity{Kind: kind, Path: path})
	testassert.Must(t, err)
	binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, project, path)
	if !errors.Is(err, expected) || binding != nil {
		t.Fatalf("unusable cwd preparation = %+v, %v; want no context and %v", binding, err, expected)
	}
	idsAfter, err := store.TaskIDs(t.Context())
	testassert.Must(t, err)
	if !slices.Equal(idsBefore, idsAfter) || !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("refused cwd changed the Native store or task inventory")
	}
}

func assertDeviceCwdReloadAndNativeProcess(t *testing.T, store *taskdir.Store, directory *taskdir.TaskDir, canonical string) {
	t.Helper()
	t.Cleanup(func() { testassert.Must(t, directory.Close()) })
	data, err := os.ReadFile(filepath.Join(directory.Dir, "task.json"))
	testassert.Must(t, err)
	var restored taskspec.TaskRecord
	testassert.Must(t, controlrecord.DecodeStrict(data, &restored))
	if restored.CanonicalCwd != canonical || restored.ConnectorContext.Project.Path != canonical {
		t.Fatal("storage changed path bytes")
	}
	custody, err := store.NewPathProjectCustody(t.Context(), *restored.ConnectorContext)
	testassert.Must(t, err)
	assertDeviceCwdLaunch(t, custody, canonical)
}

func assertDeviceCwdLaunch(t *testing.T, custody *taskdir.PathProjectCustody, canonical string) {
	t.Helper()
	testassert.Must(t, custody.WithProjectDirectory(t.Context(), func(file *os.File, launch taskconnector.ProjectLaunchContext) error {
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
	store := storefixture.Open(t, taskdir.InitStore)
	testassert.Must(t, store.EnableWorkspaceConnectorContext(t.Context(), true, false, true))
	root, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	base, err := filepath.EvalSymlinks(t.TempDir())
	testassert.Must(t, err)
	want := filepath.Join(base, "target")
	testassert.Must(t, os.MkdirAll(filepath.Join(want, "child"), 0o700))
	for _, tc := range []struct{ name, target string }{{"relative", "target/child"}, {"absolute", filepath.Join(want, "child")}} {
		t.Run(tc.name, func(t *testing.T) {
			alias := filepath.Join(base, tc.name)
			testassert.Must(t, os.Symlink(tc.target, alias))
			raw := alias + "/.."
			actual, err := os.Stat(raw)
			testassert.Must(t, err)
			expected, err := os.Stat(want)
			testassert.Must(t, err)
			if !os.SameFile(actual, expected) || filepath.Clean(raw) == want {
				t.Fatal("fixture does not distinguish native from lexical parent traversal")
			}
			identity, err := projectdir.ObservePath(t.Context(), raw)
			testassert.Must(t, err)
			if identity.Path != want {
				t.Fatalf("Native selected %q; OS resolved %q", identity.Path, want)
			}
			token, err := projecttoken.Encode(identity)
			testassert.Must(t, err)
			binding, err := store.RequireDevicePathConnectorContext(t.Context(), root, token, raw)
			testassert.Must(t, err)
			custody, err := store.NewPathProjectCustody(t.Context(), *binding)
			testassert.Must(t, err)
			assertDeviceCwdLaunch(t, custody, want)
		})
	}
}
