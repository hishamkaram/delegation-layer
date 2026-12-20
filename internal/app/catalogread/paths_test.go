package catalogread_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/pathwire"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func TestNativeReadRejectsMutationShapedFieldsBeforeOpeningRoot(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), []string{"native-read", "workspace", "--request", "-", "--root", "/absent-native-read-root", "--expected-root", strings.Repeat("a", 64), "--json"}, &stdout, &stderr, app.Dependencies{Input: strings.NewReader(`{"version":1,"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","scope":"user"}`)})
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("read refusal is not structured JSON: %s %s %v", stdout.Bytes(), stderr.Bytes(), err)
	}
	if code == 0 || response.Failure == nil || response.Failure.Code != "invalid_request" || response.Failure.Stage != "request" || response.NativeRead != nil {
		t.Fatalf("unrelated request fields were ignored: %+v", response)
	}
}

func TestPublicTaskReadAndHistoryPreserveCanonicalByteCwd(t *testing.T) {
	for _, test := range []struct{ name, directory string }{{"unicode", "cwd-λ"}, {"bytes", "cwd\xff"}} {
		t.Run(test.name, func(t *testing.T) {
			cwd := filepath.Join(t.TempDir(), test.directory)
			if err := os.Mkdir(cwd, 0o700); err != nil {
				if test.name != "bytes" || !errors.Is(err, syscall.EILSEQ) {
					t.Fatal(err)
				}
				assertPublicTaskReadCwdOSRefusal(t, cwd)
				t.Log("filesystem rejected byte cwd creation with EILSEQ; checked Native refusal and unchanged records")
				return
			}
			t.Log("filesystem accepted the cwd; checking public task, history and context projections")
			f, canonical := newTaskReadCwdFixture(t, cwd)
			assertPublicTaskReadCwd(t, f, canonical)
		})
	}
}

func assertPublicTaskReadCwd(t *testing.T, f *connectorfixture.State, cwd string) {
	t.Helper()
	before := taskfiles.Snapshot(t, f.Task.Dir)
	deps := app.Dependencies{PredicateRegistry: predicate.Default, Environment: []string{}}
	deps.Environment = []string{"HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + t.TempDir()}
	show := readPublicTaskForTest(t, f, "show", []string{f.Request.TaskID}, deps)
	assertPublicTaskShowCwd(t, show, f, cwd)
	page := readPublicTaskForTest(t, f, "list", nil, deps)
	assertPublicTaskHistoryCwd(t, page, f, cwd)
	text, encoded, err := pathwire.EncodePathJSON(cwd)
	if err != nil {
		t.Fatal(err)
	}
	context := runNativeReadForTest(t, f.Store.Root, f.RootToken, taskread.Context, taskread.CatalogRequest{Cwd: text, CwdBase64: encoded}, deps)
	if context.Context == nil || context.Context.RootToken != f.RootToken || context.Context.ProjectToken != f.ProjectToken || (context.Context.DevicePath != nil) != !utf8.ValidString(cwd) {
		t.Fatalf("cwd context changed its exact physical/device identity: %+v", context)
	}
	if after := taskfiles.Snapshot(t, f.Task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("public task/history/context read changed canonical task records")
	}
}

func assertPublicTaskShowCwd(t *testing.T, show controlresponse.Envelope, f *connectorfixture.State, cwd string) {
	t.Helper()
	if show.RootID != f.Store.RootID || show.TaskRead == nil || show.TaskRead.RootToken != f.RootToken || show.TaskRead.Task == nil || show.TaskRead.Task.Request == nil {
		t.Fatalf("show lost its root or task identity: %+v", show)
	}
	request := show.TaskRead.Task.Request
	if request.CanonicalCwd != cwd || request.TaskID != f.Request.TaskID || request.ConnectorContext == nil || !reflect.DeepEqual(request.ConnectorContext, f.Request.ConnectorContext) || !reflect.DeepEqual(request.Origin, f.Request.Origin) {
		t.Fatalf("show changed canonical cwd bytes: %+v", show)
	}
	for name, published := range map[string]string{"task.json": show.TaskRead.Task.SpecSHA256, "meta.json": show.TaskRead.Task.MetaSHA256} {
		data, err := os.ReadFile(filepath.Join(f.Task.Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		if published != hex.EncodeToString(digest[:]) {
			t.Fatalf("show changed canonical %s digest", name)
		}
	}
}

func assertPublicTaskHistoryCwd(t *testing.T, page controlresponse.Envelope, f *connectorfixture.State, cwd string) {
	t.Helper()
	if page.RootID != f.Store.RootID || page.TaskRead == nil || page.TaskRead.RootToken != f.RootToken || page.TaskRead.History == nil {
		t.Fatalf("history missing: %+v", page)
	}
	history := page.TaskRead.History
	if !history.EOF || !history.Complete || history.NextCursor != "" || history.Progress.Incomplete {
		t.Fatalf("small complete fixture lost truthful history EOF: %+v", history)
	}
	wantedText, wantedBytes := cwd, ""
	if !utf8.ValidString(cwd) {
		wantedText, wantedBytes = "", base64.StdEncoding.EncodeToString([]byte(cwd))
	}
	found := false
	for _, entry := range history.Entries {
		if entry.TaskID == f.Request.TaskID {
			found = true
			if entry.Cwd != wantedText || entry.CwdBase64 != wantedBytes {
				t.Fatalf("history changed exact text/byte cwd authority: %+v", entry)
			}
		}
	}
	if !found {
		t.Fatal("history omitted canonical byte cwd task")
	}
}

func readPublicTaskForTest(t *testing.T, f *connectorfixture.State, operation string, operands []string, deps app.Dependencies) controlresponse.Envelope {
	t.Helper()
	args := append([]string{"task-read", operation}, operands...)
	args = append(args, "--root", f.Store.Root, "--expected-root", f.RootToken, "--json")
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), args, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("task-read exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
	}
	if code != 0 {
		t.Fatalf("task-read failed: %+v", response)
	}
	return response
}

func newTaskReadCwdFixture(t *testing.T, cwd string) (*connectorfixture.State, string) {
	t.Helper()
	f := connectorfixture.Open(t)
	if err := f.Store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	var project taskdirectory.DirectoryIdentity
	if utf8.ValidString(canonical) {
		// The existing UTF-8 native-read context API observes physical identity;
		// the byte selector API retains its explicit device-path binding.
		project, err = projectdir.Observe(t.Context(), canonical)
	} else {
		project, err = projectdir.ObservePath(t.Context(), canonical)
	}
	if err != nil {
		t.Fatal(err)
	}
	token, err := projecttoken.Encode(project)
	if err != nil {
		t.Fatal(err)
	}
	var binding *taskconnector.ConnectorContext
	if utf8.ValidString(canonical) {
		binding, err = f.Store.RequireConnectorContext(t.Context(), f.RootToken, token, canonical)
	} else {
		binding, err = f.Store.RequireDevicePathConnectorContext(t.Context(), f.RootToken, token, canonical)
	}
	if err != nil {
		t.Fatal(err)
	}
	request, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = strings.Repeat("e", 32)
	request.CanonicalCwd, request.ConnectorContext = canonical, binding
	meta.TaskID = request.TaskID
	td, err := f.Store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.Task, f.Request, f.ProjectToken = td, request, token
	return f, canonical
}

func TestPublicNativeReadRejectsUnavailableByteCwd(t *testing.T) {
	// An actual absent path exercises the same refusal consumer on byte-capable
	// Linux filesystems; no valid byte directory or provider run is fabricated.
	assertPublicTaskReadCwdOSRefusal(t, filepath.Join(t.TempDir(), "absent\xff"))
}

func assertPublicTaskReadCwdOSRefusal(t *testing.T, cwd string) {
	t.Helper()
	_, lookupErr := os.Lstat(cwd)
	var pathError *os.PathError
	if !errors.As(lookupErr, &pathError) || pathError.Err == nil {
		t.Fatalf("cwd fixture lacks independent OS lookup refusal: %v", lookupErr)
	}
	identity, err := projectdir.ObservePath(t.Context(), cwd)
	if !errors.Is(err, pathError.Err) || identity != (taskdirectory.DirectoryIdentity{}) {
		t.Fatalf("Native changed independently observed OS refusal: %+v, %v", identity, err)
	}
	f := connectorfixture.Open(t)
	if err = f.Store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	before := taskfiles.Snapshot(t, f.Store.Root)
	request := taskread.CatalogRequest{Version: 1, CwdBase64: base64.StdEncoding.EncodeToString([]byte(cwd))}
	normalized, err := taskread.NormalizeCatalogRequest(taskread.Context, request)
	if err != nil || normalized.Cwd != cwd {
		t.Fatalf("byte selector failed before the OS lookup boundary: %+v, %v", normalized, err)
	}
	data, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	deps := app.Dependencies{PredicateRegistry: predicate.Default, Environment: []string{}}
	deps.Environment = []string{"HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + t.TempDir()}
	deps.Input = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), []string{"native-read", "context", "--root", f.Store.Root, "--expected-root", f.RootToken, "--request", "-", "--json"}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err = readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("Native refusal was not public structured JSON: %v", err)
	}
	assertPublicNativeCwdRefusal(t, response, code, f.Store.RootID)
	if after := taskfiles.Snapshot(t, f.Store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("refused cwd changed the root or canonical task records")
	}
}

func assertPublicNativeCwdRefusal(t *testing.T, response controlresponse.Envelope, code int, root string) {
	t.Helper()
	if code == 0 || response.RootID != root || response.NativeRead != nil || response.Failure == nil || response.Failure.Code == "" || response.Failure.Stage == "" || response.Failure.NextAction == "" {
		t.Fatalf("unsupported cwd released data or lost its checked-root refusal: %+v", response)
	}
}
