package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func TestPublicTaskReadShowsLocalTaskWithoutForgedOrigin(t *testing.T) {
	store, td, request := newAppTestTask(t, true)
	if err := store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	root, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotRebootTaskFiles(t, td.Dir)
	var stdout, stderr bytes.Buffer
	code := RunContext(t.Context(), []string{"task-read", "show", request.TaskID, "--root", store.Root, "--expected-root", root, "--json"}, &stdout, &stderr, Dependencies{})
	var response Response
	if err := decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("public task-read exit=%d stderr=%s stdout=%s: %v", code, stderr.Bytes(), stdout.Bytes(), err)
	}
	if code != 0 || response.TaskRead == nil || response.TaskRead.Task == nil || response.TaskRead.Task.Request.Origin != nil || response.TaskRead.Task.Request.TaskID != request.TaskID {
		t.Fatalf("local task read lost identity or forged origin: %+v exit=%d", response, code)
	}
	if after := snapshotRebootTaskFiles(t, td.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("task-read published or modified task records")
	}
}

func TestCurrentStatusOptInAndResolveRemainSeparate(t *testing.T) {
	f := newConnectorFixture(t)
	before := snapshotRebootTaskFiles(t, f.task.Dir)
	passive, code := f.public(t, "resolve", f.request.TaskID)
	if code != 0 || passive.TaskObservation != nil {
		t.Fatalf("passive resolve became current observation: %+v %d", passive, code)
	}
	legacy, code := f.public(t, "status", f.request.TaskID)
	if code != 0 || legacy.TaskObservation != nil {
		t.Fatalf("flagless status changed its public shape: %+v %d", legacy, code)
	}
	current, code := f.public(t, "status", f.request.TaskID, "--observe-only")
	if code != 0 || current.TaskObservation == nil || current.TaskObservation.Source != "native_current" || current.TaskObservation.Queue != nil {
		t.Fatalf("guarded current unsubmitted status failed: %+v %d", current, code)
	}
	execution := current.TaskObservation.Execution
	if execution == nil || execution.Permission != f.request.Mode || execution.PermissionIntent != nil || execution.EffectiveConfig.Containment != "fixture-only" {
		t.Fatalf("public observation lost stored execution or invented legacy intent: %+v", execution)
	}
	if after := snapshotRebootTaskFiles(t, f.task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("current status changed task records")
	}
}

func TestNativeFeatureProjectionRequiresExplicitOptIn(t *testing.T) {
	f := newConnectorFixture(t)
	legacy, modern := readContextForTest(t, f, false), readContextForTest(t, f, true)
	expected := []string{"task-observe-v1", "task-read-v1", "task-history-v1", "task-events-v1", "task-log-range-v1", "native-catalog-read-v1", "device-filesystem-v1", "gateway-permission-default-v2", "byte-path-context-v1"}
	for _, feature := range expected {
		if slices.Contains(legacy.Connector.Features, feature) {
			t.Fatalf("flagless context advertised new compiled feature %s", feature)
		}
		if !slices.Contains(modern.Connector.Features, feature) {
			t.Fatalf("opt-in context omitted %s", feature)
		}
	}
	modern.Connector.Features = slices.DeleteFunc(modern.Connector.Features, func(value string) bool { return slices.Contains(expected, value) })
	if !reflect.DeepEqual(legacy, modern) {
		t.Fatal("feature opt-in changed unrelated context fields")
	}
}

func TestGuardedInteractionRejectsDifferentOriginBeforeInboxWrite(t *testing.T) {
	f := newConnectorFixture(t)
	wrong := f.origin
	wrong.OperationID = "different"
	a := Arguments{Command: "steer", Root: f.store.Root, TaskID: f.request.TaskID, MessageID: strings.Repeat("a", 32), BriefBytes: []byte("guidance"), Connector: ConnectorArguments{ExpectedRoot: f.rootToken, ExpectedProject: f.projectToken, origin: &wrong}}
	before := snapshotRebootTaskFiles(t, f.task.Dir)
	result := interactionCommandContext(context.Background(), a, f.deps.storeDependencies())
	if !errors.Is(result.err, task.ErrRequestConflict) {
		t.Fatalf("different origin reached interaction owner: %v", result.err)
	}
	if after := snapshotRebootTaskFiles(t, f.task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("refused interaction changed task journal")
	}
}

func TestBindingProjectionRetainsNegotiatedTaskReadFields(t *testing.T) {
	view := &tasklifecycle.CurrentTaskObservation{Version: 1, Source: "native_current"}
	interaction := &task.InteractionState{Cursor: 7}
	read := &taskread.Response{Version: 1, Operation: taskread.Events}
	projected := projectConnectorOutput(Response{TaskObservation: view, Interaction: interaction, TaskRead: read}, connectorOutputBinding)
	if projected.TaskObservation != view || projected.Interaction != interaction || projected.TaskRead != read {
		t.Fatal("binding output stripped negotiated read facts")
	}
}

func TestNativeReadRejectsMutationShapedFieldsBeforeOpeningRoot(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := RunContext(t.Context(), []string{"native-read", "workspace", "--request", "-", "--root", "/absent-native-read-root", "--expected-root", strings.Repeat("a", 64), "--json"}, &stdout, &stderr, Dependencies{Input: strings.NewReader(`{"version":1,"id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","scope":"user"}`)})
	var response Response
	if err := decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("read refusal is not structured JSON: %s %s %v", stdout.Bytes(), stderr.Bytes(), err)
	}
	if code == 0 || response.Failure == nil || response.Failure.Code != "invalid_request" || response.Failure.Stage != "request" || response.NativeRead != nil {
		t.Fatalf("unrelated request fields were ignored: %+v", response)
	}
}

// Public app envelopes embed projections; their actual public decoder is the
// standard typed JSON decoder, not task control-record required-field reflection.
func decodePublicReadResponse(data []byte, response *Response) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(response)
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

func assertPublicTaskReadCwd(t *testing.T, f *connectorFixture, cwd string) {
	t.Helper()
	before := snapshotRebootTaskFiles(t, f.task.Dir)
	deps := f.deps
	deps.Environment = []string{"HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + t.TempDir()}
	show := readPublicTaskForTest(t, f, "show", []string{f.request.TaskID}, deps)
	assertPublicTaskShowCwd(t, show, f, cwd)
	page := readPublicTaskForTest(t, f, "list", nil, deps)
	assertPublicTaskHistoryCwd(t, page, f, cwd)
	text, encoded, err := task.EncodePathJSON(cwd)
	if err != nil {
		t.Fatal(err)
	}
	context := runNativeReadForTest(t, f.store.Root, f.rootToken, taskread.Context, taskread.CatalogRequest{Cwd: text, CwdBase64: encoded}, deps)
	if context.Context == nil || context.Context.RootToken != f.rootToken || context.Context.ProjectToken != f.projectToken || (context.Context.DevicePath != nil) != !utf8.ValidString(cwd) {
		t.Fatalf("cwd context changed its exact physical/device identity: %+v", context)
	}
	if after := snapshotRebootTaskFiles(t, f.task.Dir); !reflect.DeepEqual(before, after) {
		t.Fatal("public task/history/context read changed canonical task records")
	}
}

func assertPublicTaskShowCwd(t *testing.T, show Response, f *connectorFixture, cwd string) {
	t.Helper()
	if show.RootID != f.store.RootID || show.TaskRead == nil || show.TaskRead.RootToken != f.rootToken || show.TaskRead.Task == nil || show.TaskRead.Task.Request == nil {
		t.Fatalf("show lost its root or task identity: %+v", show)
	}
	request := show.TaskRead.Task.Request
	if request.CanonicalCwd != cwd || request.TaskID != f.request.TaskID || request.ConnectorContext == nil || !reflect.DeepEqual(request.ConnectorContext, f.request.ConnectorContext) || !reflect.DeepEqual(request.Origin, f.request.Origin) {
		t.Fatalf("show changed canonical cwd bytes: %+v", show)
	}
	for name, published := range map[string]string{"task.json": show.TaskRead.Task.SpecSHA256, "meta.json": show.TaskRead.Task.MetaSHA256} {
		data, err := os.ReadFile(filepath.Join(f.task.Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		if published != hex.EncodeToString(digest[:]) {
			t.Fatalf("show changed canonical %s digest", name)
		}
	}
}

func assertPublicTaskHistoryCwd(t *testing.T, page Response, f *connectorFixture, cwd string) {
	t.Helper()
	if page.RootID != f.store.RootID || page.TaskRead == nil || page.TaskRead.RootToken != f.rootToken || page.TaskRead.History == nil {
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
		if entry.TaskID == f.request.TaskID {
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

func readPublicTaskForTest(t *testing.T, f *connectorFixture, operation string, operands []string, deps Dependencies) Response {
	t.Helper()
	args := append([]string{"task-read", operation}, operands...)
	args = append(args, "--root", f.store.Root, "--expected-root", f.rootToken, "--json")
	var stdout, stderr bytes.Buffer
	code := RunContext(t.Context(), args, &stdout, &stderr, deps)
	var response Response
	if err := decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("task-read exit=%d stdout=%s stderr=%s: %v", code, stdout.Bytes(), stderr.Bytes(), err)
	}
	if code != 0 {
		t.Fatalf("task-read failed: %+v", response)
	}
	return response
}

func newTaskReadCwdFixture(t *testing.T, cwd string) (*connectorFixture, string) {
	t.Helper()
	f := newConnectorFixture(t)
	if err := f.store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	var project task.DirectoryIdentity
	if utf8.ValidString(canonical) {
		// The existing UTF-8 native-read context API observes physical identity;
		// the byte selector API retains its explicit device-path binding.
		project, err = taskdir.ObserveProjectContext(t.Context(), canonical)
	} else {
		project, err = taskdir.ObservePathProjectContext(t.Context(), canonical)
	}
	if err != nil {
		t.Fatal(err)
	}
	token, err := taskdir.ProjectToken(project)
	if err != nil {
		t.Fatal(err)
	}
	var binding *task.ConnectorContext
	if utf8.ValidString(canonical) {
		binding, err = f.store.RequireConnectorContext(t.Context(), f.rootToken, token, canonical)
	} else {
		binding, err = f.store.RequireDevicePathConnectorContext(t.Context(), f.rootToken, token, canonical)
	}
	if err != nil {
		t.Fatal(err)
	}
	request, meta, err := f.task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID = strings.Repeat("e", 32)
	request.CanonicalCwd, request.ConnectorContext = canonical, binding
	meta.TaskID = request.TaskID
	td, err := f.store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.task, f.request, f.projectToken = td, request, token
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
	identity, err := taskdir.ObservePathProjectContext(t.Context(), cwd)
	if !errors.Is(err, pathError.Err) || identity != (task.DirectoryIdentity{}) {
		t.Fatalf("Native changed independently observed OS refusal: %+v, %v", identity, err)
	}
	f := newConnectorFixture(t)
	if err = f.store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	before := snapshotRebootTaskFiles(t, f.store.Root)
	request := taskread.CatalogRequest{Version: 1, CwdBase64: base64.StdEncoding.EncodeToString([]byte(cwd))}
	normalized, err := taskread.NormalizeCatalogRequest(taskread.Context, request)
	if err != nil || normalized.Cwd != cwd {
		t.Fatalf("byte selector failed before the OS lookup boundary: %+v, %v", normalized, err)
	}
	data, err := task.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	deps := f.deps
	deps.Environment = []string{"HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + t.TempDir()}
	deps.Input = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	code := RunContext(t.Context(), []string{"native-read", "context", "--root", f.store.Root, "--expected-root", f.rootToken, "--request", "-", "--json"}, &stdout, &stderr, deps)
	var response Response
	if err = decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("Native refusal was not public structured JSON: %v", err)
	}
	assertPublicNativeCwdRefusal(t, response, code, f.store.RootID)
	if after := snapshotRebootTaskFiles(t, f.store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("refused cwd changed the root or canonical task records")
	}
}

func assertPublicNativeCwdRefusal(t *testing.T, response Response, code int, root string) {
	t.Helper()
	if code == 0 || response.RootID != root || response.NativeRead != nil || response.Failure == nil || response.Failure.Code == "" || response.Failure.Stage == "" || response.Failure.NextAction == "" {
		t.Fatalf("unsupported cwd released data or lost its checked-root refusal: %+v", response)
	}
}

func readContextForTest(t *testing.T, f *connectorFixture, optIn bool) Response {
	t.Helper()
	args := []string{"context", "inspect", "--root", f.store.Root, "--json"}
	if optIn {
		args = append(args, "--include-native-features")
	}
	var stdout, stderr bytes.Buffer
	if code := Run(args, &stdout, &stderr, f.deps); code != 0 {
		t.Fatalf("context exit=%d stderr=%s stdout=%s", code, stderr.Bytes(), stdout.Bytes())
	}
	var response Response
	if err := decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestNativeFeatureProjectionKeepsPersistedDeviceReadinessSeparate(t *testing.T) {
	f := newConnectorFixture(t)
	before := readContextForTest(t, f, true)
	if slices.Contains(before.Connector.Features, task.DevicePathContextFeature) {
		t.Fatal("compiled feature projection fabricated persisted device path readiness")
	}
	if err := f.store.EnableWorkspaceConnectorContext(t.Context(), true, false, true); err != nil {
		t.Fatal(err)
	}
	after := readContextForTest(t, f, true)
	if !slices.Contains(after.Connector.Features, task.DevicePathContextFeature) {
		t.Fatal("explicit persisted device path activation was not advertised")
	}
	if before.Connector.RootToken != after.Connector.RootToken {
		t.Fatal("feature activation changed selected root identity")
	}
}
