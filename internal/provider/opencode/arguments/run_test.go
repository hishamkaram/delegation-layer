package arguments

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacypermission"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestRunArgumentsMapCallerModeAndContinuation(t *testing.T) {
	readOnly := ocfixture.ProfileRequest(oclaunch.ModeReadOnly)
	requireRunArguments(t, readOnly, oclaunch.ACP, []string{"acp"})
	requireRunArguments(t, readOnly, oclaunch.NativeV2, []string{"run", "--format", "json", "--standalone", "--agent", nativemode.ReadOnlyAgent})
	requireRunArguments(t, readOnly, oclaunch.NativeV1, []string{"run", "--format", "json", "--dir", readOnly.CanonicalCwd, "--agent", nativemode.ReadOnlyAgent})
	requireRunArguments(t, readOnly, oclaunch.Pure, []string{"run", "--format", "json", "--dir", readOnly.CanonicalCwd, "--agent", legacypermission.ReadOnlyAgent, "--pure"})

	write := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
	write.RequestedConfig.Model = "anthropic/claude-sonnet"
	write.RequestedConfig.Effort = "high"
	write.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: ocfixture.Session, PredecessorTaskID: ocfixture.TaskID}
	// ACP carries the agent, model, effort and exact session in protocol
	// requests, never in argv.
	requireRunArguments(t, write, oclaunch.ACP, []string{"acp"})
	requireRunArguments(t, write, oclaunch.NativeV2, []string{"run", "--format", "json", "--standalone", "--agent", nativemode.WorkspaceWriteAgent, "--model", "anthropic/claude-sonnet#high", "--auto", "--session", ocfixture.Session})
	requireRunArguments(t, write, oclaunch.NativeV1, []string{"run", "--format", "json", "--dir", write.CanonicalCwd, "--agent", nativemode.WorkspaceWriteAgent, "--model", "anthropic/claude-sonnet", "--variant", "high", "--auto", "--session", ocfixture.Session})
	requireRunArguments(t, write, oclaunch.Pure, []string{"run", "--format", "json", "--dir", write.CanonicalCwd, "--agent", legacypermission.WorkspaceWriteAgent, "--pure", "--model", "anthropic/claude-sonnet", "--variant", "high", "--auto", "--session", ocfixture.Session})
}

func TestCurrentRunArgumentsSelectModelVariant(t *testing.T) {
	cases := map[string]struct {
		model, effort string
		want          []string
	}{
		"no model or effort":            {want: []string{}},
		"default effort keeps no model": {effort: "default", want: []string{}},
		"model without effort":          {model: "anthropic/claude-sonnet", want: []string{"--model", "anthropic/claude-sonnet"}},
		"default effort keeps model":    {model: "anthropic/claude-sonnet", effort: "default", want: []string{"--model", "anthropic/claude-sonnet"}},
		"embedded variant is kept":      {model: "anthropic/claude-sonnet#max", effort: "default", want: []string{"--model", "anthropic/claude-sonnet#max"}},
		"effort joins model":            {model: "openai/gpt-5", effort: "minimal", want: []string{"--model", "openai/gpt-5#minimal"}},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			request := ocfixture.ProfileRequest(oclaunch.ModeReadOnly)
			request.RequestedConfig.Model, request.RequestedConfig.Effort = testCase.model, testCase.effort
			want := append([]string{"run", "--format", "json", "--standalone", "--agent", nativemode.ReadOnlyAgent}, testCase.want...)
			requireRunArguments(t, request, oclaunch.NativeV2, want)
		})
	}
}

func TestCurrentRunArgumentsRejectUnrepresentableEffort(t *testing.T) {
	cases := map[string]struct{ model, effort, message string }{
		"effort without model":         {effort: "high", message: "requires an explicit model"},
		"effort with embedded variant": {model: "anthropic/claude-sonnet#max", effort: "high", message: "already names a variant"},
		"effort with separator":        {model: "anthropic/claude-sonnet", effort: "high#max", message: "must not contain"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			request := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
			request.RequestedConfig.Model, request.RequestedConfig.Effort = testCase.model, testCase.effort
			_, err := Run(request, oclaunch.NativeV2)
			if !errors.Is(err, nativemode.ErrUnsupportedProfile) || !strings.Contains(err.Error(), testCase.message) {
				t.Fatalf("error=%v want nativemode.ErrUnsupportedProfile containing %q", err, testCase.message)
			}
		})
	}
	// The historical native dialect recorded effort as --variant without a
	// model; reconstruction of such a record must keep that argv.
	request := ocfixture.ProfileRequest(oclaunch.ModeReadOnly)
	request.RequestedConfig.Effort = "high"
	requireRunArguments(t, request, oclaunch.NativeV1, []string{"run", "--format", "json", "--dir", request.CanonicalCwd, "--agent", nativemode.ReadOnlyAgent, "--variant", "high"})
}

func requireRunArguments(t *testing.T, request taskspec.TaskRecord, dialect oclaunch.Dialect, want []string) {
	t.Helper()
	got, err := Run(request, dialect)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("dialect %d argv=%q want=%q", dialect, got, want)
	}
}

func TestRuntimeRequirementsMatchEachDialectLaunch(t *testing.T) {
	cases := map[oclaunch.Dialect][]string{
		oclaunch.NativeV2: {"--format", "--session", "--model", "--agent", "--auto", "--standalone"},
		oclaunch.NativeV1: {"--format", "--dir", "--session", "--model", "--variant", "--agent", "--auto"},
		oclaunch.Pure:     {"--format", "--dir", "--session", "--model", "--variant", "--agent", "--pure", "--auto"},
	}
	request := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
	request.RequestedConfig.Model, request.RequestedConfig.Effort = "anthropic/claude-sonnet", "high"
	request.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: ocfixture.Session, PredecessorTaskID: ocfixture.TaskID}
	for dialect, want := range cases {
		requirements, err := dialect.Requirements()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(requirements.HelpArgs, []string{"run"}) || !slices.Equal(requirements.RequiredFlags, want) {
			t.Fatalf("dialect %d requirements=%+v want flags %q", dialect, requirements, want)
		}
		arguments, err := Run(request, dialect)
		if err != nil {
			t.Fatal(err)
		}
		for _, argument := range arguments {
			if strings.HasPrefix(argument, "--") && !slices.Contains(requirements.RequiredFlags, argument) {
				t.Fatalf("dialect %d launches unprobed flag %q", dialect, argument)
			}
		}
	}
}

func TestRunArgumentsRejectInvalidRequests(t *testing.T) {
	cases := map[string]func(*taskspec.TaskRecord){
		"provider": func(r *taskspec.TaskRecord) { r.Provider = "other:run" },
		"mode":     func(r *taskspec.TaskRecord) { r.Mode = "unsupported" },
		"permission mismatch": func(r *taskspec.TaskRecord) {
			r.RequestedConfig.Permission = oclaunch.ModeReadOnly
		},
		"native timeout":       func(r *taskspec.TaskRecord) { r.RequestedConfig.NativeTimeout = "1s" },
		"empty budget":         func(r *taskspec.TaskRecord) { r.BudgetNanos = 0 },
		"unlimited with nanos": func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "unlimited" },
		"malformed budget":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "soon" },
		"noncanonical budget":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "120s" },
		"omitted budget text":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "" },
		"empty brief":          func(r *taskspec.TaskRecord) { r.BriefLength = 0 },
		"relative cwd":         func(r *taskspec.TaskRecord) { r.CanonicalCwd = "relative" },
		"bad model":            func(r *taskspec.TaskRecord) { r.RequestedConfig.Model = "bad\nmodel" },
		"bad effort":           func(r *taskspec.TaskRecord) { r.RequestedConfig.Effort = "bad\teffort" },
		"bad continuation": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: "latest", PredecessorTaskID: ocfixture.TaskID}
		},
	}
	for name, mutate := range cases {
		for _, dialect := range []oclaunch.Dialect{oclaunch.ACP, oclaunch.NativeV2} {
			t.Run(fmt.Sprintf("%s/%d", name, dialect), func(t *testing.T) {
				request := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
				mutate(&request)
				if _, err := Run(request, dialect); !errors.Is(err, nativemode.ErrUnsupportedProfile) {
					t.Fatalf("error=%v want unsupported profile", err)
				}
			})
		}
	}
}

// The task budget is not an OpenCode native option, so an unlimited budget
// keeps the finite request's exact argv in every launch dialect, including an
// exact continuation.
func TestRunArgumentsAcceptUnlimitedBudgetWithoutNativeChange(t *testing.T) {
	finite := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
	finite.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: ocfixture.Session, PredecessorTaskID: ocfixture.TaskID}
	unlimited := finite
	unlimited.RequestedConfig.Budget, unlimited.BudgetNanos = "unlimited", 0
	for _, dialect := range []oclaunch.Dialect{oclaunch.ACP, oclaunch.NativeV2, oclaunch.NativeV1, oclaunch.Pure} {
		want, err := Run(finite, dialect)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Run(unlimited, dialect); err != nil || !slices.Equal(got, want) {
			t.Fatalf("dialect %d unlimited argv=%q err=%v, want %q", dialect, got, err, want)
		}
	}
}
