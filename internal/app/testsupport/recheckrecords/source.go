package recheckrecords

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/earlyclose"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	claudeidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const Answer = "principal answer"

// Source is one sealed historical Claude-stream predicate
// whose recorded interpretation rejects provider-native follow-up evidence
// that the current follow-up revision accepts.
type Source struct {
	Provider    string
	Interactive bool
	// opaqueContent adds an unknown content block to the root follow-up
	// message. The frozen scoped revisions accept the neutral follow-up cycle
	// and reject only that block; the current follow-up revisions accept both.
	OpaqueContent bool
	// refusedPrincipal makes the caller's result a provider refusal, which
	// every revision rejects.
	RefusedPrincipal bool
	// Continuable records the launch environment, runner and session, which a
	// continuation needs.
	Continuable bool
	Reference   predicateref.PredicateRef
	Target      predicateref.PredicateRef
}

// Scoped reports whether reference is one of the eight frozen
// scoped revisions: print native-permissions-v4 (read-only) and -v5 (write),
// interactive-v5, and CCR v5 and v5-modeled. Each was the current revision
// before the advisory wire projection and is identified by its exact digest.
func Scoped(reference predicateref.PredicateRef) bool {
	switch reference.Version + "@" + reference.SHA256 {
	case "native-permissions-v4@b3c26a3eae4e39d6a68f55e191b7ac2aa7f05476103ee2d111de0fd873880f0d",
		"native-permissions-v5@27bf2e76be4185559ecaa8cfbd404d81744281298b6a29b6bf99ab4e1f4b1b29",
		"interactive-v5@9a104f6c0941b9604ce04a5fe209699de17a3e1ac659e30a58b99ec32939b7d0",
		"interactive-v5@bd63d2e508a83af6e92ccd98dee85eded7ab2ca484d44d388af3b66bc405a2d5",
		"ccr-foreground-v5@54250742f26a4f9e4fe1378d9dad1b85f5e3793d5f4ebdcf7b1ed6e3d96c3a44",
		"ccr-foreground-v5@468b9b0e25cd7d9936ef2293197ba6b72f16ac2aa9546eac70f837b7f5fdcb59",
		"ccr-foreground-v5-modeled@7483b129ea91cc745e5a45573df3669a7297b98b8bf43d2c1f28a3edae874f3c",
		"ccr-foreground-v5-modeled@e8413e812488699abb7b6c1695665927dfd39d820cb54ebe380b7cb8cdf4da61":
		return true
	default:
		return false
	}
}

// Expected is an independent oracle for the current
// Claude-stream revisions over a valid fixture stream: every nonempty root
// result is an answer; one answer is published exactly, and several are framed
// in stream order with their decoded UTF-8 byte lengths.
func Expected(t *testing.T, stdout string) string {
	t.Helper()
	type answer struct {
		index        int
		origin, body string
	}
	var answers []answer
	for line := range strings.SplitSeq(strings.TrimSuffix(stdout, "\n"), "\n") {
		var record struct {
			Type   string `json:"type"`
			Result string `json:"result"`
			Index  int    `json:"result_index"`
			Origin *struct {
				Kind string `json:"kind"`
			} `json:"origin"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record.Type != "result" || record.Result == "" {
			continue
		}
		origin := "caller"
		if record.Origin != nil {
			origin = record.Origin.Kind
		}
		answers = append(answers, answer{index: record.Index, origin: origin, body: record.Result})
	}
	if len(answers) == 1 {
		return answers[0].body
	}
	var framed strings.Builder
	framed.WriteString("[delegate responses v1]\n")
	for _, a := range answers {
		fmt.Fprintf(&framed, "[delegate response result_index=%d origin=%s bytes=%d]\n%s\n", a.index, a.origin, len(a.body), a.body)
	}
	return framed.String()
}

// Rejected seals the source's recheck stream and requires
// the source to publish its original rejection.
func Rejected(t *testing.T, registry predicate.Registry, source Source) (string, string) {
	t.Helper()
	root, taskID, outcome := Seal(t, registry, source)
	if outcome.Verdict != task.VerdictRejected {
		t.Fatalf("source %s outcome verdict=%q diagnostics=%+v, want rejected", source.Reference.Version, outcome.Verdict, outcome.Diagnostics)
	}
	return root, taskID
}

// Seal seals the source's recheck stream in a production
// task store and collects it under the source.
func Seal(t *testing.T, registry predicate.Registry, source Source) (string, string, *taskoutcome.OutcomeRecord) {
	t.Helper()
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), registry)
	if err != nil {
		t.Fatal(err)
	}
	closeStore := earlyclose.Register(t, "store", store)
	taskID := strings.Repeat("f", 32)
	td := Create(t, store, taskID, source)
	closeTask := earlyclose.Register(t, "task", td)
	session, err := claudeidentity.FreshSessionID(store.RootID, taskID)
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	writeProviderRecheckEvidence(t, td, source, Stdout(source, session))
	if source.Continuable {
		if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: source.Provider, ConversationID: session}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", source.Reference); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	outcome, cleanupErr, collectErr := td.Collect(source.Reference)
	if cleanupErr != nil || collectErr != nil || outcome == nil {
		t.Fatalf("source outcome=%+v cleanup=%v err=%v", outcome, cleanupErr, collectErr)
	}
	root := store.Root
	closeTask()
	closeStore()
	return root, taskID, outcome
}

// writeProviderRecheckEvidence writes the raw stream; the runner owns the
// sealed interaction journal for interactive tasks.
func writeProviderRecheckEvidence(t *testing.T, td *taskdir.TaskDir, source Source, stdout string) {
	t.Helper()
	if source.Interactive {
		if err := td.BeginInteraction(); err != nil {
			t.Fatal(err)
		}
	}
	if err := td.WriteRawFiles(stdout, ""); err != nil {
		t.Fatal(err)
	}
	if source.Interactive {
		if err := td.SealInteraction(); err != nil {
			t.Fatal(err)
		}
	}
}

func Create(t *testing.T, store *taskdir.Store, taskID string, source Source) *taskdir.TaskDir {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("brief")
	requested := taskrequest.TaskConfig{Permission: source.Reference.Mode, Budget: "1m0s", Interactive: source.Interactive}
	if source.Provider == ccrcontract.Provider {
		requested.Model = "fixture-alias"
	}
	digest := taskdigest.ComputeSHA256([]byte("provider-recheck"))
	request := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: taskID, Provider: source.Provider, Mode: source.Reference.Mode, CanonicalCwd: cwd, RequestedConfig: requested, BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	meta := &metarecord.MetaRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: taskID, RequestedConfig: requested, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "provider-owned", Approval: "native", Digest: digest}, Containment: "provider-owned", Approval: "native", ProviderExecutable: "/tmp/provider-recheck", ProviderVersion: "fixture", PublisherBuild: "app-test", PublisherVersion: "app-test", Predicate: source.Reference, SupervisorConfig: supervisorref.SupervisorRef{ClientExecutable: "/tmp/app-pueue", ClientSHA256: digest, ResolvedConfigSHA256: digest, ConfigPath: "/tmp/app-pueue.yml", ConfigDigest: digest, Endpoint: "unix:/tmp/app-pueue.sock", ObservedVersion: pueuefixture.FixtureVersion}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if source.Continuable {
		meta.Environment, meta.EnvironmentRecorded = []string{"HOME=" + cwd, "PATH=/usr/bin:/bin"}, true
		meta.RunnerExecutable, meta.RunnerOwnership = "/tmp/delegate-run", metarecord.RunnerOwnershipManaged
	}
	td, err := store.CreateTask(taskID, request, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	return td
}

// Stdout is a neutral Claude stream: the caller's principal
// result, a nested agent message, then a provider-native task-notification
// cycle with repeated same-session init. Interactive sources observe it after
// input closure. Every revision before the scoped one, including the unscoped
// interactive-v4, rejects it. With opaqueContent the root follow-up message
// also carries an unknown content block, which every frozen revision including
// the scoped ones rejects; the current follow-up revisions publish every root
// answer from either stream. With refusedPrincipal the caller's result is a
// provider refusal that every revision rejects.
func Stdout(source Source, session string) string {
	permission := "plan"
	if source.Reference.Mode == config.ModeWorkspaceWrite {
		permission = "bypassPermissions"
	}
	init := fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"claude_code_version":"fixture","apiKeySource":"none","cwd":"/workspace","tools":["Read"],"mcp_servers":[],"model":"fixture","permissionMode":%q}`, session, permission)
	result := `{"type":"result","subtype":"success","is_error":false,"result":%q,"stop_reason":"end_turn","session_id":%q,"terminal_reason":"completed","queued_turn_count":0,"num_turns":1%s}`
	principal := fmt.Sprintf(result, Answer, session, `,"result_index":0`)
	if source.RefusedPrincipal {
		principal = strings.Replace(principal, `"stop_reason":"end_turn"`, `"stop_reason":"refusal"`, 1)
	}
	lines := []string{init, principal}
	if source.Interactive {
		lines = append(lines, `{"type":"system","subtype":"session_state_changed","state":"idle"}`)
	}
	content := `{"type":"text","text":"neutral"}`
	if source.OpaqueContent {
		content += `,{"type":"server_tool_use_v9","id":"srvtoolu_fixture","input":{}}`
	}
	lines = append(lines,
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"parent_tool_use_id":"toolu_nested_agent","message":{"content":[{"type":"text","text":"nested"}]}}`, session),
		init,
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"parent_tool_use_id":null,"message":{"content":[%s]}}`, session, content),
		fmt.Sprintf(result, "neutral", session, `,"result_index":1,"origin":{"kind":"task-notification","producer":"session-task","runId":"run-1"}`))
	return strings.Join(lines, "\n") + "\n"
}
