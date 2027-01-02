package arguments

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestPrintArgumentsPreserveContainmentAndTaskOwnedFilesOnResume(t *testing.T) {
	request := clrequestfixture.Request()
	args, inputs, err := PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--print", "--input-format", "text", "--output-format", "stream-json", "--verbose", "--permission-mode", "plan", "--permission-prompts", "none"}
	fresh, err := clidentity.FreshSessionID(request.RootID, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(args, append(slices.Clone(want), "--session-id", fresh)) {
		t.Fatalf("fresh argv=%q", args)
	}
	if len(inputs) != 0 {
		t.Fatalf("native configuration declarations=%+v", inputs)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: clcontract.Provider, ConversationID: fresh, PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	resumed, resumeInputs, err := PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(resumed, append(slices.Clone(want), "--resume", fresh)) || len(resumeInputs) != 0 {
		t.Fatalf("resume changed native argv or input declarations: %q %+v", resumed, resumeInputs)
	}
}

func TestPrintArgumentsPassModelAndEffortAndOmitDefault(t *testing.T) {
	request := clrequestfixture.Request()
	request.RequestedConfig.Model = "claude-sonnet-4"
	request.RequestedConfig.Effort = "max"
	args, inputs, err := PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := clidentity.FreshSessionID(request.RootID, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--print", "--input-format", "text", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "plan", "--permission-prompts", "none",
		"--model", "claude-sonnet-4", "--effort", "max", "--session-id", fresh,
	}
	if !slices.Equal(args, want) || len(inputs) != 0 {
		t.Fatalf("argv=%q inputs=%+v", args, inputs)
	}
	request.RequestedConfig.Effort = "default"
	args, _, err = PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "--effort") || slices.Contains(args, "--model") == false {
		t.Fatalf("default effort was not omitted: %q", args)
	}
}

func TestLegacyPrintArgumentsPreserveHistoricalRestrictionsAndInputs(t *testing.T) {
	request := clrequestfixture.Request()
	args, inputs, err := LegacyPrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--safe-mode", "--restricted", "--tools", "--disallowedTools", "--strict-mcp-config", "--mcp-config", "--settings", "--disable-slash-commands", "--no-chrome"} {
		if !slices.Contains(args, flag) {
			t.Fatalf("legacy argv omitted %s: %q", flag, args)
		}
	}
	if len(inputs) != 2 || inputs[0].Name != "claude-profile.json" || inputs[1].Name != "empty-mcp.json" {
		t.Fatalf("legacy input declarations=%+v", inputs)
	}
}

func TestPrintArgumentsUseNativeWorkspaceWritePermission(t *testing.T) {
	request := clrequestfixture.Request()
	request.Mode = clcontract.WorkspaceWriteMode
	request.RequestedConfig.Permission = clcontract.WorkspaceWriteMode
	args, inputs, err := PrintArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "bypassPermissions") || slices.Contains(args, "acceptEdits") || slices.Contains(args, "--safe-mode") || slices.Contains(args, "--restricted") {
		t.Fatalf("workspace-write argv=%q", args)
	}
	if len(inputs) != 0 {
		t.Fatalf("workspace-write profile inputs=%+v", inputs)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: clcontract.Provider, ConversationID: "123e4567-e89b-12d3-a456-426614174000", PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	resumed, _, err := PrintArguments(request)
	if err != nil || !slices.Contains(resumed, "--resume") || !slices.Contains(resumed, request.PriorSession.ConversationID) {
		t.Fatalf("workspace-write continuation argv=%q err=%v", resumed, err)
	}
}

func TestPrintArgumentsRejectUnsupportedRequests(t *testing.T) {
	cases := map[string]func(*taskspec.TaskRecord){
		"provider":      func(r *taskspec.TaskRecord) { r.Provider = "codex:exec" },
		"mode":          func(r *taskspec.TaskRecord) { r.Mode = "workspace-write" },
		"model newline": func(r *taskspec.TaskRecord) { r.RequestedConfig.Model = "other\nmodel" },
		"effort tab":    func(r *taskspec.TaskRecord) { r.RequestedConfig.Effort = "max\t" },
		"oversized model": func(r *taskspec.TaskRecord) {
			r.RequestedConfig.Model = strings.Repeat("m", controlrecord.MaxControlRecordSize+1)
		},
		"timeout":              func(r *taskspec.TaskRecord) { r.RequestedConfig.NativeTimeout = "3s" },
		"budget":               func(r *taskspec.TaskRecord) { r.BudgetNanos = 0 },
		"unlimited with nanos": func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "unlimited" },
		"malformed budget":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "soon" },
		"noncanonical budget":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "120s" },
		"omitted budget text":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "" },
		"brief":                func(r *taskspec.TaskRecord) { r.BriefLength = 0 },
		"oversized brief":      func(r *taskspec.TaskRecord) { r.BriefLength = task.MaxBriefSize + 1 },
		"workspace":            func(r *taskspec.TaskRecord) { r.CanonicalCwd = "relative" },
		"unclean workspace":    func(r *taskspec.TaskRecord) { r.CanonicalCwd = "/workspace/../elsewhere" },
		"task ID":              func(r *taskspec.TaskRecord) { r.TaskID = "invalid" },
		"root ID":              func(r *taskspec.TaskRecord) { r.RootID = "invalid" },
		"session alias": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: clcontract.Provider, ConversationID: "latest"}
		},
		"foreign session": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: "codex:exec", ConversationID: "d3d3d3d3-d3d3-53d3-a3d3-d3d3d3d3d3d3", PredecessorTaskID: r.TaskID}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request := clrequestfixture.Request()
			mutate(&request)
			if _, _, err := PrintArguments(request); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// The task budget is not a Claude native option, so an unlimited budget keeps
// the finite request's exact fresh and resumed argv.
func TestPrintArgumentsAcceptUnlimitedBudgetWithoutNativeChange(t *testing.T) {
	finite := clrequestfixture.Request()
	unlimited := finite
	unlimited.RequestedConfig.Budget, unlimited.BudgetNanos = "unlimited", 0
	session, err := clidentity.FreshSessionID(finite.RootID, finite.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, prior := range []*taskspec.PriorSession{nil, {Provider: clcontract.Provider, ConversationID: session, PredecessorTaskID: "abcdef0123456789abcdef0123456789"}} {
		finite.PriorSession, unlimited.PriorSession = prior, prior
		want, wantInputs, err := PrintArguments(finite)
		if err != nil {
			t.Fatal(err)
		}
		got, inputs, err := PrintArguments(unlimited)
		if err != nil || !slices.Equal(got, want) || len(inputs) != len(wantInputs) {
			t.Fatalf("unlimited argv=%q inputs=%+v err=%v, want %q", got, inputs, err, want)
		}
	}
}

// TestInteractiveArgumentsFollowTheAdmittedRevision proves only the current
// interactive revision asks Claude to echo input, explains guidance, and drops
// the plan approval that nobody can give; a task admitted under interactive-v8
// keeps the arguments it recorded.
func TestInteractiveArgumentsFollowTheAdmittedRevision(t *testing.T) {
	request := clrequestfixture.Request()
	request.RequestedConfig.Interactive = true
	fresh, err := clidentity.FreshSessionID(request.RootID, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	retained := []string{
		"--print", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "plan", "--permission-prompts", "host", "--permission-prompt-tool", "stdio",
	}
	guided := append(slices.Clone(retained), "--replay-user-messages", "--append-system-prompt",
		`This task runs under Delegate. While you work, Delegate may pass on guidance from the agent that assigned this task. It starts with: Guidance from "<label>", sent through Delegate while you work. Treat it as part of your assignment, within the task's existing scope and permissions.`,
		"--disallowedTools", "EnterPlanMode,ExitPlanMode")
	for name, tc := range map[string]struct {
		reference predicateref.PredicateRef
		want      []string
	}{
		"interactive-v8": {clcontract.AuthenticationInteractionReference(request.Mode), retained},
		"interactive-v9": {clcontract.InteractionReference(request.Mode), guided},
	} {
		args, _, argsErr := PrintArgumentsWithPermission(request, "plan", tc.reference)
		if argsErr != nil || !slices.Equal(args, append(slices.Clone(tc.want), "--session-id", fresh)) {
			t.Errorf("%s argv=%q err=%v", name, args, argsErr)
		}
	}
}
