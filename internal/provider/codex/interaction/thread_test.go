package interaction_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type nativeRequest struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

func decodeRequest(t *testing.T, frame []byte) nativeRequest {
	t.Helper()
	var request nativeRequest
	if err := json.Unmarshal(frame, &request); err != nil {
		t.Fatal(err)
	}
	return request
}

// receiveLive delivers one stdout line through the path live execution selects
// for the protocol's revision.
func receiveLive(protocol exectransport.InteractionProtocol, line string) (exectransport.InteractionUpdate, error) {
	if current, ok := protocol.(recordProtocol); ok && current.UseRecordCapture() {
		return current.ReceiveRecord(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))})
	}
	return protocol.Receive([]byte(line))
}

func startedIn(directory string) func(string) bool {
	return func(reported string) bool { return reported == directory }
}

// threadSetup starts a protocol and returns it with the thread request it sent.
func threadSetup(t *testing.T, request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error, revision cxinteraction.Revision) (exectransport.InteractionProtocol, nativeRequest) {
	t.Helper()
	protocol, err := cxinteraction.NewProtocol(request, expected, record, revision, startedIn(request.CanonicalCwd))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = protocol.Start([]byte("brief")); err != nil {
		t.Fatal(err)
	}
	setup, err := receiveLive(protocol, `{"id":"delegate-init","result":{}}`)
	if err != nil || len(setup.Outbound) != 2 {
		t.Fatalf("thread setup=%q err=%v", setup.Outbound, err)
	}
	return protocol, decodeRequest(t, setup.Outbound[1])
}

// threadResponse is Codex's answer to a thread request. The fields are result
// members after the thread, such as `,"cwd":"/project"`.
func threadResponse(fields string) string {
	return fmt.Sprintf(`{"id":"delegate-thread","result":{"thread":{"id":%q}%s}}`, cxfixture.ThreadID, fields)
}

func reportedDirectory(directory string) string {
	return fmt.Sprintf(`,"cwd":%q`, directory)
}

// Codex saves a project as trusted in the user's config.toml when a writable
// thread/start names a directory, so a fresh task relies on the directory
// Codex was started in. A resumed thread names it, because Codex otherwise
// returns to the directory saved with the thread.
func TestOnlyResumedThreadsNameTheTaskDirectory(t *testing.T) {
	sandboxes := map[string]string{
		cxcontract.Mode:               "read-only",
		cxcontract.WorkspaceWriteMode: "workspace-write",
		cxcontract.UnrestrictedMode:   "danger-full-access",
	}
	for mode, sandbox := range sandboxes {
		for _, revision := range cxinteraction.Revisions() {
			t.Run(fmt.Sprintf("%s/revision=%d", mode, revision), func(t *testing.T) {
				request, _, profile := interactiveRequest(t, mode)
				request.RequestedConfig.Model = "fixture-model"
				if profile.Plan.Directory != request.CanonicalCwd {
					t.Fatalf("Codex starts in %q, not the task directory %q", profile.Plan.Directory, request.CanonicalCwd)
				}
				_, fresh := threadSetup(t, request, tasksession.SessionExpectation{}, nil, revision)
				requireRequest(t, fresh, "thread/start", map[string]any{"approvalPolicy": "never", "sandbox": sandbox, "model": "fixture-model"})

				_, resumed := threadSetup(t, request, tasksession.SessionExpectation{Required: true, ID: cxfixture.ThreadID}, nil, revision)
				requireRequest(t, resumed, "thread/resume", map[string]any{
					"approvalPolicy": "never", "sandbox": sandbox, "model": "fixture-model",
					"threadId": cxfixture.ThreadID, "cwd": request.CanonicalCwd,
				})
			})
		}
	}
}

// A codex command that changes directory before starting Codex would run the
// task with another project's configuration.
func TestBriefIsSentOnlyWhenCodexReportsTheTaskDirectory(t *testing.T) {
	request := cxprofile.Request()
	for name, test := range map[string]struct {
		fields   string
		accepted bool
	}{
		"task directory":    {reportedDirectory(request.CanonicalCwd), true},
		"another directory": {reportedDirectory("/another/project"), false},
		"no report":         {"", false},
		"unreadable report": {`,"cwd":7`, false},
	} {
		for _, revision := range cxinteraction.Revisions() {
			for _, expected := range []tasksession.SessionExpectation{{}, {Required: true, ID: cxfixture.ThreadID}} {
				t.Run(fmt.Sprintf("%s/revision=%d/resume=%t", name, revision, expected.Required), func(t *testing.T) {
					requireBrief(t, request, expected, revision, threadResponse(test.fields+`,"sandbox":{"type":"readOnly"}`), test.accepted)
				})
			}
		}
	}
}

func TestPreparedTaskComparesCodexDirectoryWithItsOwn(t *testing.T) {
	_, _, profile := interactiveRequest(t, cxcontract.Mode)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(profile.Plan.Directory, alias); err != nil {
		t.Fatal(err)
	}
	for directory, want := range map[string]error{alias: nil, t.TempDir(): cxoutcome.ErrStartupDirectory} {
		session := startLiveSession(t, profile, tasksession.SessionExpectation{}, nil)
		if _, err := session.feed(`{"id":"delegate-init","result":{}}`); err != nil {
			t.Fatal(err)
		}
		if _, err := session.feed(threadResponse(reportedDirectory(directory) + `,"sandbox":{"type":"readOnly"}`)); !errors.Is(err, want) {
			t.Fatalf("directory %q err=%v, want %v", directory, err, want)
		}
	}
}

// requireBrief checks that Delegate records the session and sends the task
// after an accepted thread response, and does neither after a refused one.
func requireBrief(t *testing.T, request taskspec.TaskRecord, expected tasksession.SessionExpectation, revision cxinteraction.Revision, response string, accepted bool) {
	t.Helper()
	recorded := 0
	protocol, _ := threadSetup(t, request, expected, func(tasksession.SessionIdentity) error { recorded++; return nil }, revision)
	update, err := receiveLive(protocol, response)
	if !accepted {
		if !errors.Is(err, cxoutcome.ErrStartupDirectory) || len(update.Outbound) != 0 || recorded != 0 {
			t.Fatalf("outbound=%q recorded=%d err=%v", update.Outbound, recorded, err)
		}
		return
	}
	if err != nil || len(update.Outbound) != 1 || recorded != 1 {
		t.Fatalf("outbound=%q recorded=%d err=%v", update.Outbound, recorded, err)
	}
	requireRequest(t, decodeRequest(t, update.Outbound[0]), "turn/start", map[string]any{
		"threadId": cxfixture.ThreadID, "input": []any{map[string]any{"type": "text", "text": "brief", "textElements": []any{}}},
	})
}

// The sealed text is saved with the task and read back later, possibly by a
// newer Delegate, so these literals must not change.
func TestSetupRefusalTellsTheUserWhatToFix(t *testing.T) {
	const incomplete = "\nevidence fault: raw files do not match sealed manifest: Codex interactive turn did not complete successfully"
	for name, test := range map[string]struct {
		mode, fields, sealed, code, advice string
	}{
		"startup directory": {
			mode: cxcontract.WorkspaceWriteMode, fields: `,"cwd":"/another/project"`,
			sealed: "interactive protocol did not complete: codex did not start in the task directory" + incomplete,
			code:   "startup_directory_mismatch", advice: "Check that the codex command does not change directory",
		},
		"full access": {
			mode: cxcontract.UnrestrictedMode, fields: reportedDirectory(cxprofile.Request().CanonicalCwd) + `,"sandbox":{"type":"workspaceWrite"}`,
			sealed: "interactive protocol did not complete: codex did not confirm the requested full-access sandbox: unsupported_permission: codex:exec does not support unrestricted; submit an explicit supported permission" + incomplete,
			code:   "full_access_unconfirmed", advice: "or request workspace-write",
		},
	} {
		for _, revision := range cxinteraction.Revisions() {
			t.Run(fmt.Sprintf("%s/revision=%d", name, revision), func(t *testing.T) {
				request := cxprofile.Request()
				request.Mode = test.mode
				protocol, _ := threadSetup(t, request, tasksession.SessionExpectation{}, nil, revision)
				response := fmt.Sprintf(`{"id":"delegate-thread","result":{"thread":{"id":%q}%s}}`, cxfixture.ThreadID, test.fields)
				_, refusal := receiveLive(protocol, response)
				if sealed := exectransport.InteractionFault(errors.Join(refusal, protocol.Complete())); sealed != test.sealed {
					t.Fatalf("sealed %q, want %q", sealed, test.sealed)
				}
				requireSetupDiagnostic(t, revision, test.sealed, test.code, test.advice)
				requireSetupDiagnostic(t, revision, test.sealed+"\ncapture failed", "provider_failed", "")
			})
		}
	}
}

func TestRecordFaultDoesNotBlameCodex(t *testing.T) {
	const sealed = "interactive protocol did not complete: delegate could not use its interaction record: lock acquisition busy"
	for _, revision := range cxinteraction.Revisions() {
		requireSetupDiagnostic(t, revision, sealed, "interaction_record_failed", "The provider did not cause this.")
	}
}

func requireSetupDiagnostic(t *testing.T, revision cxinteraction.Revision, sealed, code, advice string) {
	t.Helper()
	result, _ := traceRun{revision: revision, lines: handledSetupTrace()[:4], seal: func(seal *exitrecord.ProviderExitRecord) { seal.Error = sealed }}.evaluate(t)
	if result.Verdict != task.VerdictRejected {
		t.Fatalf("result=%+v", result)
	}
	if revision == cxinteraction.Historical {
		if len(result.Diagnostics) != 0 {
			t.Fatalf("the frozen first revision published %+v", result.Diagnostics)
		}
		return
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != code || !strings.Contains(result.Diagnostics[0].Message, advice) {
		t.Fatalf("diagnostics=%+v, want %s", result.Diagnostics, code)
	}
}

func requireRequest(t *testing.T, got nativeRequest, method string, params map[string]any) {
	t.Helper()
	if got.Method != method || !reflect.DeepEqual(got.Params, params) {
		t.Fatalf("%s params=%v, want %s params=%v", got.Method, got.Params, method, params)
	}
}
