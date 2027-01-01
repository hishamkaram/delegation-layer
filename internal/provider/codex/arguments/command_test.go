package arguments

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestExecArgumentsUseNativePermissionsBeforeResume(t *testing.T) {
	request := cxprofile.Request()
	want := []string{
		"exec", "--json", "--color", "never", "--sandbox", "read-only", "-c", `approval_policy="never"`,
		"--cd", request.CanonicalCwd, "--output-last-message", "", "--skip-git-repo-check", "-",
	}
	args, output, err := ExecArguments(request)
	if err != nil || !slices.Equal(args, want) || output != 11 {
		t.Fatalf("fresh argv=%q output=%d err=%v", args, output, err)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: cxcontract.Provider, ConversationID: "0199a213-81c0-7800-8aa1-bbab2a035a53", PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	want = append(want[:len(want)-1], "resume", request.PriorSession.ConversationID, "-")
	args, output, err = ExecArguments(request)
	if err != nil || !slices.Equal(args, want) || output != 11 {
		t.Fatalf("resume argv=%q output=%d err=%v", args, output, err)
	}
}

func TestReviewArgumentsUseExplicitTargetAndReadOnlyMode(t *testing.T) {
	request := cxprofile.Request()
	request.Provider = cxcontract.ReviewProvider
	request.RequestedConfig.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted}
	want := []string{
		"exec", "--json", "--ephemeral", "-c", `approval_policy="never"`, "-c", `sandbox_mode="read-only"`,
		"review", "--uncommitted",
	}
	args, output, err := ReviewArguments(request)
	if err != nil || !slices.Equal(args, want) || output != -1 {
		t.Fatalf("review argv=%q output=%d err=%v", args, output, err)
	}
	for _, target := range []*reviewtarget.ReviewTarget{
		{Kind: reviewtarget.ReviewTargetBase, Value: "main"},
		{Kind: reviewtarget.ReviewTargetCommit, Value: "0123456789abcdef"},
	} {
		request.RequestedConfig.ReviewTarget = target
		args, _, err = ReviewArguments(request)
		if err != nil || !slices.Contains(args, "--"+target.Kind) || !slices.Contains(args, target.Value) {
			t.Fatalf("review target=%+v argv=%q err=%v", target, args, err)
		}
	}
	request.RequestedConfig.Model = "gpt-5.6"
	request.RequestedConfig.Effort = "high"
	args, output, err = ReviewArguments(request)
	if err != nil || output != -1 || !slices.Contains(args, "--model") ||
		!slices.Contains(args, "gpt-5.6") || !slices.Contains(args, `model_reasoning_effort="high"`) {
		t.Fatalf("review model/effort argv=%q output=%d err=%v", args, output, err)
	}
}

func TestReviewArgumentsRejectUnsupportedRequests(t *testing.T) {
	request := cxprofile.Request()
	request.Provider = cxcontract.ReviewProvider
	request.RequestedConfig.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted}
	for name, mutate := range map[string]func(*taskspec.TaskRecord){
		"missing target": func(r *taskspec.TaskRecord) { r.RequestedConfig.ReviewTarget = nil },
		"workspace write": func(r *taskspec.TaskRecord) {
			r.Mode = cxcontract.WorkspaceWriteMode
			r.RequestedConfig.Permission = cxcontract.WorkspaceWriteMode
		},
		"interactive":          func(r *taskspec.TaskRecord) { r.RequestedConfig.Interactive = true },
		"unlimited with nanos": func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "unlimited" },
		"malformed budget":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "soon" },
		"continuation": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: cxcontract.ReviewProvider, ConversationID: cxfixture.ThreadID, PredecessorTaskID: cxfixture.TaskID}
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := request
			mutate(&candidate)
			if _, _, err := ReviewArguments(candidate); !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
				t.Fatalf("got %v, want unsupported profile", err)
			}
		})
	}
}

func TestExecArgumentsPassModelAndEffortWithNativeEncoding(t *testing.T) {
	request := cxprofile.Request()
	request.RequestedConfig.Model = "gpt-5.6"
	request.RequestedConfig.Effort = `high "mode"`
	want := []string{
		"exec", "--json", "--color", "never", "--sandbox", "read-only", "-c", `approval_policy="never"`,
		"--model", "gpt-5.6", "-c", `model_reasoning_effort="high \"mode\""`,
		"--cd", request.CanonicalCwd, "--output-last-message", "", "--skip-git-repo-check", "-",
	}
	args, output, err := ExecArguments(request)
	if err != nil || !slices.Equal(args, want) || output != 15 {
		t.Fatalf("argv=%q output=%d err=%v", args, output, err)
	}
}

func TestExecArgumentsDoNotInjectRemovedConfigOverrides(t *testing.T) {
	args, _, err := ExecArguments(cxprofile.Request())
	if err != nil {
		t.Fatal(err)
	}
	for _, removed := range []string{
		"--ignore-user-config", "--ignore-rules", "--strict-config",
		"features.shell_snapshot=false", "features.shell_snapshot_v2=false",
		"features.apps=false", "features.hooks=false", "features.plugins=false",
		`cli_auth_credentials_store="file"`,
	} {
		if slices.Contains(args, removed) {
			t.Fatalf("native Codex argv retained removed override %q: %q", removed, args)
		}
	}
}

func TestLegacyExecArgumentsRetainHistoricalControls(t *testing.T) {
	args, output, err := LegacyExecArguments(cxprofile.Request())
	if err != nil {
		t.Fatal(err)
	}
	for _, historical := range []string{"--ignore-user-config", "--ignore-rules", "--strict-config", "features.shell_snapshot_v2=false"} {
		if !slices.Contains(args, historical) {
			t.Fatalf("historical Codex argv lost %q: %q", historical, args)
		}
	}
	if output != 30 {
		t.Fatalf("historical output index=%d want 30", output)
	}
}

func TestExecArgumentsUseNativeWorkspaceWriteSandbox(t *testing.T) {
	request := cxprofile.Request()
	request.Mode = cxcontract.WorkspaceWriteMode
	request.RequestedConfig.Permission = cxcontract.WorkspaceWriteMode
	args, output, err := ExecArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	if args[5] != "workspace-write" || output != 11 {
		t.Fatalf("workspace-write argv=%q output=%d", args, output)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: cxcontract.Provider, ConversationID: "0199a213-81c0-7800-8aa1-bbab2a035a53", PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	resumed, _, err := ExecArguments(request)
	if err != nil || !slices.Contains(resumed, "resume") || !slices.Contains(resumed, request.PriorSession.ConversationID) || resumed[5] != "workspace-write" {
		t.Fatalf("workspace-write continuation argv=%q err=%v", resumed, err)
	}
}

func TestExecArgumentsRejectUnsupportedRequests(t *testing.T) {
	cases := map[string]func(*taskspec.TaskRecord){
		"native timeout": func(r *taskspec.TaskRecord) { r.RequestedConfig.NativeTimeout = "3s" },
		"model newline":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Model = "model\nname" },
		"effort tab":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Effort = "high\t" },
		"oversized model": func(r *taskspec.TaskRecord) {
			r.RequestedConfig.Model = strings.Repeat("m", controlrecord.MaxControlRecordSize+1)
		},
		"unbounded":            func(r *taskspec.TaskRecord) { r.BudgetNanos = 0 },
		"unlimited with nanos": func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "unlimited" },
		"malformed budget":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "soon" },
		"noncanonical budget":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "120s" },
		"omitted budget text":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "" },
		"oversized":            func(r *taskspec.TaskRecord) { r.BriefLength = task.MaxBriefSize + 1 },
		"empty brief":          func(r *taskspec.TaskRecord) { r.BriefLength = 0 },
		"relative workspace":   func(r *taskspec.TaskRecord) { r.CanonicalCwd = "relative" },
		"session name": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: cxcontract.Provider, ConversationID: "latest"}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			request := cxprofile.Request()
			mutate(&request)
			if _, _, err := ExecArguments(request); !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
				t.Fatalf("got %v, want unsupported profile", err)
			}
		})
	}
}

// The task budget is not a Codex native option, so an unlimited budget keeps
// the finite request's exact exec, continuation and review argv.
func TestArgumentsAcceptUnlimitedBudgetWithoutNativeChange(t *testing.T) {
	finite := cxprofile.Request()
	unlimited := finite
	unlimited.RequestedConfig.Budget, unlimited.BudgetNanos = "unlimited", 0
	requireSameExecArguments(t, "fresh", finite, unlimited)
	prior := &taskspec.PriorSession{Provider: cxcontract.Provider, ConversationID: "0199a213-81c0-7800-8aa1-bbab2a035a53", PredecessorTaskID: "abcdef0123456789abcdef0123456789"}
	finite.PriorSession, unlimited.PriorSession = prior, prior
	requireSameExecArguments(t, "continuation", finite, unlimited)

	for _, request := range []*taskspec.TaskRecord{&finite, &unlimited} {
		request.Provider, request.PriorSession = cxcontract.ReviewProvider, nil
		request.RequestedConfig.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetUncommitted}
	}
	want, _, err := ReviewArguments(finite)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := ReviewArguments(unlimited); err != nil || !slices.Equal(got, want) {
		t.Fatalf("unlimited review argv=%q err=%v, want %q", got, err, want)
	}
}

func requireSameExecArguments(t *testing.T, label string, finite, unlimited taskspec.TaskRecord) {
	t.Helper()
	want, wantOutput, err := ExecArguments(finite)
	if err != nil {
		t.Fatal(err)
	}
	got, output, err := ExecArguments(unlimited)
	if err != nil || !slices.Equal(got, want) || output != wantOutput {
		t.Fatalf("%s unlimited argv=%q output=%d err=%v, want %q", label, got, output, err, want)
	}
}
