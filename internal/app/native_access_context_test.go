package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestDeviceContextInspectAndGuardedDispatchKeepNativeSymlinkParent(t *testing.T) {
	f := newConnectorFixture(t)
	if err := f.store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	raw, want := nativeSymlinkParent(t)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"context", "inspect", "--root", f.store.Root, "--cwd", raw, "--device-path", "--json"}, &stdout, &stderr, f.deps)
	var inspected Response
	if decodeErr := decodePublicReadResponse(stdout.Bytes(), &inspected); decodeErr != nil {
		t.Fatalf("context exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), decodeErr)
	}
	identity, err := taskdir.ObservePathProjectContext(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := taskdir.ProjectToken(identity)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || inspected.Connector == nil || inspected.Connector.ProjectToken != expected {
		t.Fatalf("context cleaned symlink/.. before Native resolution: %+v exit=%d", inspected, code)
	}
	f.projectToken = inspected.Connector.ProjectToken
	f.origin.OperationID = "symlink-parent-dispatch"
	calls := 0
	refusal := errors.New("fixture stops after provider preparation input")
	f.deps.ResourceChecker = fixtureResources
	f.deps.PrepareProfile = func(request task.TaskRecord) (PreparedProfile, error) {
		calls++
		if request.CanonicalCwd != want || request.ConnectorContext == nil || request.ConnectorContext.DevicePath == nil {
			t.Errorf("dispatch changed inspected Native cwd identity: %+v", request)
		}
		return PreparedProfile{}, refusal
	}
	brief := filepath.Join(t.TempDir(), "brief.txt")
	writeAppTestFile(t, brief, []byte("bounded preparation"))
	response, code := runDeviceDispatchForTest(t, f, raw, brief)
	if code == 0 || calls != 1 || response.Failure == nil || response.Failure.Stage != "prepare-provider" {
		t.Fatalf("guarded CLI did not reach canonical preparation input: calls=%d exit=%d %+v", calls, code, response)
	}
}

func nativeSymlinkParent(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "target")
	if err = os.MkdirAll(filepath.Join(want, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "link")
	if err = os.Symlink(filepath.Join(want, "child"), alias); err != nil {
		t.Fatal(err)
	}
	raw := alias + "/.."
	return raw, want
}

func runDeviceDispatchForTest(t *testing.T, f *connectorFixture, cwd, brief string) (Response, int) {
	t.Helper()
	origin, err := task.MarshalCanonical(f.origin)
	if err != nil {
		t.Fatal(err)
	}
	deps := f.deps
	deps.Input = bytes.NewReader(origin)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"dispatch", "--id", strings.Repeat("1", 32), "--provider", "codex:exec", "--cwd", cwd, "--device-path", "--budget", "1m", "--brief", brief, "--root", f.store.Root, "--expected-root", f.rootToken, "--expected-project", f.projectToken, "--origin", "-", "--json"}, &stdout, &stderr, deps)
	var response Response
	if err = decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("dispatch exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
	}
	return response, code
}
