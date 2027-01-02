package arguments

import (
	"errors"
	"slices"
	"strings"
	"testing"

	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/guidance"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestForegroundArgumentsAndExactContinuation(t *testing.T) {
	request := requestfixture.Request()
	request.RequestedConfig.Effort = "high"
	args, permission, err := ForPreparation(request, ccrcontract.ResumeRoutePreparation)
	if err != nil {
		t.Fatal(err)
	}
	session, err := clidentity.FreshSessionID(request.RootID, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"launch", "--model", "local-model", "--auth-mode", "provider-only", "--print", "--permission-mode", "plan", "--", "--input-format", "text", "--output-format", "stream-json", "--verbose", "--permission-prompts", "none", "--effort", "high", "--session-id", session}
	if !slices.Equal(args, expected) || permission != "plan" {
		t.Fatalf("args=%v permission=%s", args, permission)
	}
	request.Mode, request.RequestedConfig.Permission = "workspace-write", "workspace-write"
	request.RequestedConfig.Effort = "default"
	request.PriorSession = &taskspec.PriorSession{Provider: ccrcontract.Provider, ConversationID: session, PredecessorTaskID: strings.Repeat("c", 32)}
	args, permission, err = ForPreparation(request, ccrcontract.ResumeRoutePreparation)
	if err != nil {
		t.Fatal(err)
	}
	expected = []string{"launch", "--resume-route", "--print", "--permission-mode", "bypassPermissions", "--", "--input-format", "text", "--output-format", "stream-json", "--verbose", "--permission-prompts", "none", "--resume", session}
	if permission != "bypassPermissions" || !slices.Equal(args, expected) || slices.Contains(args, "--model") || slices.Contains(args, "--auth-mode") || slices.Contains(args, "--session-id") {
		t.Fatalf("resume argv=%v", args)
	}
	request.PriorSession.Provider = clcontract.Provider
	if _, _, err := ForPreparation(request, ccrcontract.ResumeRoutePreparation); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("cross-adapter continuation: %v", err)
	}
}

// TestInteractiveArgumentsAddOnlyTheHostProtocol keeps CCR's own launch flags
// and changes nothing but Claude's stream options.
func TestInteractiveArgumentsAddOnlyTheHostProtocol(t *testing.T) {
	request := requestfixture.Request()
	request.RequestedConfig.Interactive = true
	request.PriorSession = &taskspec.PriorSession{Provider: ccrcontract.Provider, ConversationID: "session", PredecessorTaskID: strings.Repeat("c", 32)}
	for revision, launch := range map[ccrcontract.PreparationRevision][]string{
		ccrcontract.ResumeRoutePreparation: {"launch", "--resume-route"},
		ccrcontract.LegacyPreparation:      {"launch", "--model", "local-model", "--auth-mode", "provider-only"},
	} {
		args, permission, err := ForPreparation(request, revision)
		if err != nil || permission != "plan" {
			t.Fatalf("permission=%q err=%v", permission, err)
		}
		expected := slices.Concat(launch, []string{
			"--print", "--permission-mode", "plan", "--", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
			"--permission-prompts", "host", "--permission-prompt-tool", "stdio", "--replay-user-messages", "--append-system-prompt", guidance.SystemPrompt,
			"--disallowedTools", "EnterPlanMode,ExitPlanMode", "--resume", "session",
		})
		if !slices.Equal(args, expected) {
			t.Errorf("args=%q want %q", args, expected)
		}
	}
}
