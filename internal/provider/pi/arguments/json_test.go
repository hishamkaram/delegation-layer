package arguments

import (
	"errors"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestJSONArgumentsMapCallerPermissionAndContinuation(t *testing.T) {
	readOnly := pifixture.Request(picontract.ModeReadOnly)
	args, err := printArguments(readOnly)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--mode", "json", "--tools", picontract.ReadOnlyTools, "--no-extensions"}
	if !slices.Equal(args, want) {
		t.Fatalf("read-only argv=%q want=%q", args, want)
	}
	args, err = JsonArgumentsForProfileWithSessionDir(readOnly, true, true, "/home/pi/sessions/project")
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"--mode", "json", "--tools", picontract.ReadOnlyTools, "--no-extensions", "--session-dir", "/home/pi/sessions/project"}
	if !slices.Equal(args, want) {
		t.Fatalf("pinned read-only argv=%q want=%q", args, want)
	}

	write := pifixture.Request(config.ModeWorkspaceWrite)
	write.RequestedConfig.Model = "openai/gpt-5"
	write.RequestedConfig.Effort = "high"
	write.PriorSession = &taskspec.PriorSession{Provider: picontract.Provider, ConversationID: pifixture.UUID, PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	args, err = printArguments(write)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"--mode", "json", "--tools", picontract.WorkspaceWriteTools, "--model", "openai/gpt-5", "--thinking", "high", "--session", pifixture.UUID}
	if !slices.Equal(args, want) {
		t.Fatalf("workspace-write argv=%q want=%q", args, want)
	}
	if !slices.Contains(args, "--tools") || slices.Contains(args, picontract.ReadOnlyTools) {
		t.Fatalf("workspace-write argv=%q", args)
	}
	if slices.Contains(args, "--no-extensions") {
		t.Fatalf("workspace-write argv disabled native extensions: %q", args)
	}
	if _, err = LegacyJSONArguments(write); !errors.Is(err, picontract.ErrUnsupportedProfile) {
		t.Fatalf("legacy workspace-write error=%v want unsupported profile", err)
	}
}

// An interactive task launches Pi like an ordinary one, apart from the mode.
func TestInteractiveArgumentsDifferOnlyInTheirMode(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		request := pifixture.Request(mode)
		request.RequestedConfig.Model = "openai/gpt-5"
		request.RequestedConfig.Effort = "high"
		request.PriorSession = &taskspec.PriorSession{Provider: picontract.Provider, ConversationID: pifixture.UUID, PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
		ordinary, err := JsonArgumentsForProfileWithSessionDir(request, true, true, "/sessions")
		if err != nil {
			t.Fatal(err)
		}
		request.RequestedConfig.Interactive = true
		interactive, err := JsonArgumentsForProfileWithSessionDir(request, true, true, "/sessions")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(interactive[:2], []string{"--mode", "rpc"}) || !slices.Equal(interactive[2:], ordinary[2:]) {
			t.Fatalf("interactive argv=%q ordinary argv=%q", interactive, ordinary)
		}
	}
}

func TestLegacyJSONArgumentsRetainHistoricalStartupControls(t *testing.T) {
	args, err := LegacyJSONArguments(pifixture.Request(picontract.ModeReadOnly))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--mode", "json", "--tools", picontract.ReadOnlyTools, "--no-extensions", "--offline"}
	if !slices.Equal(args, want) {
		t.Fatalf("historical argv=%q want=%q", args, want)
	}
}

func TestJSONArgumentsRejectUnsupportedRequests(t *testing.T) {
	cases := map[string]func(*taskspec.TaskRecord){
		"provider":             func(r *taskspec.TaskRecord) { r.Provider = config.ProviderCodexExec },
		"permission mismatch":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Permission = config.ModeWorkspaceWrite },
		"unknown mode":         func(r *taskspec.TaskRecord) { r.Mode = "prompt"; r.RequestedConfig.Permission = "prompt" },
		"native timeout":       func(r *taskspec.TaskRecord) { r.RequestedConfig.NativeTimeout = "1s" },
		"bad model":            func(r *taskspec.TaskRecord) { r.RequestedConfig.Model = " model" },
		"budget":               func(r *taskspec.TaskRecord) { r.BudgetNanos = 0 },
		"unlimited with nanos": func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "unlimited" },
		"malformed budget":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "soon" },
		"noncanonical budget":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "60s" },
		"omitted budget text":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "" },
		"brief":                func(r *taskspec.TaskRecord) { r.BriefLength = 0 },
		"workspace":            func(r *taskspec.TaskRecord) { r.CanonicalCwd = "relative" },
		"task ID":              func(r *taskspec.TaskRecord) { r.TaskID = "bad" },
		"session": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: picontract.Provider, ConversationID: "latest", PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request := pifixture.Request(picontract.ModeReadOnly)
			mutate(&request)
			if _, err := printArguments(request); !errors.Is(err, picontract.ErrUnsupportedProfile) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// The task budget is not a Pi native option, so an unlimited budget keeps the
// finite request's exact argv, including an exact continuation.
func TestJSONArgumentsAcceptUnlimitedBudgetWithoutNativeChange(t *testing.T) {
	finite := pifixture.Request(config.ModeWorkspaceWrite)
	finite.PriorSession = &taskspec.PriorSession{Provider: picontract.Provider, ConversationID: pifixture.UUID, PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	unlimited := finite
	unlimited.RequestedConfig.Budget, unlimited.BudgetNanos = "unlimited", 0
	want, err := printArguments(finite)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := printArguments(unlimited); err != nil || !slices.Equal(got, want) {
		t.Fatalf("unlimited argv=%q err=%v, want %q", got, err, want)
	}
}
