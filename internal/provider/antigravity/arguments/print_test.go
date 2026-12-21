package arguments

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestPrintArgumentsFreshAndExactResume(t *testing.T) {
	request := agyfixture.Request()
	want := []string{"--sandbox", "--mode", "accept-edits", "--add-dir", request.CanonicalCwd, "--output-format", "json", "--input-format", "text", "--disable-slash-commands", "--print-timeout", "2m0s"}
	got, err := Print(request)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("fresh arguments = %q, %v", got, err)
	}
	request.RequestedConfig.Effort = "default"
	request.PriorSession = &taskspec.PriorSession{Provider: agycontract.Provider, ConversationID: "b4fb555c-9c20-4aba-b048-6ef3512a4633"}
	want = append(want, "--conversation", request.PriorSession.ConversationID)
	got, err = Print(request)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("resume arguments = %q, %v", got, err)
	}
}

func TestPrintArgumentsReadOnlyUsesNativePlanMode(t *testing.T) {
	request := agyfixture.Request()
	request.Mode = agycontract.ModeReadOnly
	request.RequestedConfig.Permission = agycontract.ModeReadOnly
	want := []string{"--sandbox", "--mode", "plan", "--add-dir", request.CanonicalCwd, "--output-format", "json", "--input-format", "text", "--disable-slash-commands", "--print-timeout", "2m0s"}
	got, err := Print(request)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("read-only arguments = %q, %v", got, err)
	}
}

func TestPrintArgumentsPassModelAndEffort(t *testing.T) {
	request := agyfixture.Request()
	request.RequestedConfig.Model = "gemini-3-pro"
	request.RequestedConfig.Effort = "high"
	want := []string{"--sandbox", "--mode", "accept-edits", "--add-dir", request.CanonicalCwd, "--output-format", "json", "--input-format", "text", "--disable-slash-commands", "--print-timeout", "2m0s", "--model", "gemini-3-pro", "--effort", "high"}
	got, err := Print(request)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("model and effort arguments = %q, %v", got, err)
	}
}

func TestPrintArgumentsRejectUnsupportedRequests(t *testing.T) {
	cases := map[string]func(*taskspec.TaskRecord){
		"missing workspace":    func(r *taskspec.TaskRecord) { r.CanonicalCwd = "" },
		"relative workspace":   func(r *taskspec.TaskRecord) { r.CanonicalCwd = "relative" },
		"unclean workspace":    func(r *taskspec.TaskRecord) { r.CanonicalCwd = "/work/../other" },
		"permission mismatch":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Permission = "read-only" },
		"provider mismatch":    func(r *taskspec.TaskRecord) { r.Provider = "codex:exec" },
		"zero budget":          func(r *taskspec.TaskRecord) { r.BudgetNanos = 0 },
		"negative budget":      func(r *taskspec.TaskRecord) { r.BudgetNanos = -1 },
		"unlimited with nanos": func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "unlimited" },
		"malformed budget":     func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "soon" },
		"noncanonical budget":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "120s" },
		"omitted budget text":  func(r *taskspec.TaskRecord) { r.RequestedConfig.Budget = "" },
		"model newline":        func(r *taskspec.TaskRecord) { r.RequestedConfig.Model = "some\nmodel" },
		"effort tab":           func(r *taskspec.TaskRecord) { r.RequestedConfig.Effort = "max\t" },
		"oversized model": func(r *taskspec.TaskRecord) {
			r.RequestedConfig.Model = strings.Repeat("m", controlrecord.MaxControlRecordSize+1)
		},
		"resume selector": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: agycontract.Provider, ConversationID: "--last"}
		},
		"resume provider": func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: "codex:exec", ConversationID: "b4fb555c-9c20-4aba-b048-6ef3512a4633"}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			request := agyfixture.Request()
			change(&request)
			arguments, err := Print(request)
			if !errors.Is(err, agycontract.ErrUnsupportedProfile) || arguments != nil {
				t.Fatalf("unsupported request produced argv %q, error %v", arguments, err)
			}
		})
	}
}

func TestPrintArgumentsNativeTimeoutKeepsOuterBudget(t *testing.T) {
	request := agyfixture.Request()
	request.RequestedConfig.NativeTimeout = "3s"
	arguments, err := Print(request)
	if err != nil {
		t.Fatal(err)
	}
	if arguments[len(arguments)-1] != "3s" || request.BudgetNanos != int64(2*time.Minute) {
		t.Fatalf("native timeout or budget changed unexpectedly: %q %+v", arguments, request)
	}
	for _, value := range []string{"0s", "-1s", "121s", "not-a-duration"} {
		request.RequestedConfig.NativeTimeout = value
		if _, err = Print(request); !errors.Is(err, agycontract.ErrUnsupportedProfile) {
			t.Errorf("invalid timeout %q accepted: %v", value, err)
		}
	}
}

// agy documents --print-timeout 0 as waiting until the turn completes. An
// unlimited budget without a native timeout maps to it, with no invented
// finite deadline, and an exact continuation keeps its conversation.
func TestPrintArgumentsMapUnlimitedBudgetToUnboundedPrintTimeout(t *testing.T) {
	request := agyfixture.Request()
	request.RequestedConfig.Budget, request.BudgetNanos = "unlimited", 0
	want := []string{"--sandbox", "--mode", "accept-edits", "--add-dir", request.CanonicalCwd, "--output-format", "json", "--input-format", "text", "--disable-slash-commands", "--print-timeout", "0s"}
	got, err := Print(request)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("unlimited arguments = %q, %v", got, err)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: agycontract.Provider, ConversationID: "b4fb555c-9c20-4aba-b048-6ef3512a4633"}
	want = append(want, "--conversation", request.PriorSession.ConversationID)
	if got, err = Print(request); err != nil || !slices.Equal(got, want) {
		t.Fatalf("unlimited continuation arguments = %q, %v", got, err)
	}
}

// An unlimited budget has no enclosing bound, so an explicit positive native
// timeout is passed as given even beyond any finite budget; invalid timeouts
// are still refused.
func TestPrintArgumentsUnlimitedBudgetKeepsExplicitNativeTimeout(t *testing.T) {
	request := agyfixture.Request()
	request.RequestedConfig.Budget, request.BudgetNanos = "unlimited", 0
	request.RequestedConfig.NativeTimeout = "1000h0m0s"
	arguments, err := Print(request)
	if err != nil || arguments[len(arguments)-2] != "--print-timeout" || arguments[len(arguments)-1] != "1000h0m0s" {
		t.Fatalf("unlimited native timeout arguments = %q, %v", arguments, err)
	}
	for _, value := range []string{"0s", "-1s", "not-a-duration"} {
		request.RequestedConfig.NativeTimeout = value
		if arguments, err = Print(request); !errors.Is(err, agycontract.ErrUnsupportedProfile) || arguments != nil {
			t.Errorf("invalid timeout %q with unlimited budget produced %q, %v", value, arguments, err)
		}
	}
}
