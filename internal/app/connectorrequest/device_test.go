package connectorrequest_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func TestDeviceContextInspectAndGuardedDispatchKeepNativeSymlinkParent(t *testing.T) {
	f := connectorfixture.Open(t)
	deps := connectorDependencies()
	if err := f.Store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	raw, want := nativeSymlinkParent(t)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"context", "inspect", "--root", f.Store.Root, "--cwd", raw, "--device-path", "--json"}, &stdout, &stderr, deps)
	var inspected controlresponse.Envelope
	if decodeErr := readresponse.Decode(stdout.Bytes(), &inspected); decodeErr != nil {
		t.Fatalf("context exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), decodeErr)
	}
	identity, err := projectdir.ObservePath(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := projecttoken.Encode(identity)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || inspected.Connector == nil || inspected.Connector.ProjectToken != expected {
		t.Fatalf("context cleaned symlink/.. before Native resolution: %+v exit=%d", inspected, code)
	}
	f.ProjectToken = inspected.Connector.ProjectToken
	f.Origin.OperationID = "symlink-parent-dispatch"
	calls := 0
	refusal := errors.New("fixture stops after provider preparation input")
	deps.ResourceChecker = resourcecheck.Clear()
	deps.PrepareProfile = func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		calls++
		if request.CanonicalCwd != want || request.ConnectorContext == nil || request.ConnectorContext.DevicePath == nil {
			t.Errorf("dispatch changed inspected Native cwd identity: %+v", request)
		}
		return providerprofile.PreparedProfile{}, refusal
	}
	brief := filepath.Join(t.TempDir(), "brief.txt")
	testfile.Write(t, brief, []byte("bounded preparation"))
	response, code := runDeviceDispatchForTest(t, f, deps, raw, brief)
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

func runDeviceDispatchForTest(t *testing.T, f *connectorfixture.State, deps app.Dependencies, cwd, brief string) (controlresponse.Envelope, int) {
	t.Helper()
	origin, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	deps.Input = bytes.NewReader(origin)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"dispatch", "--id", strings.Repeat("1", 32), "--provider", "codex:exec", "--cwd", cwd, "--device-path", "--budget", "1m", "--brief", brief, "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--origin", "-", "--json"}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err = readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("dispatch exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
	}
	return response, code
}
