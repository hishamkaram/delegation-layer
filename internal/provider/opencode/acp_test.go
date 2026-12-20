package opencode

import (
	"slices"
	"testing"

	ocargs "github.com/hishamkaram/delegation-layer/internal/provider/opencode/arguments"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestACPRuntimeRequirementsInventNoFlag(t *testing.T) {
	request := ocfixture.ProfileRequest(oclaunch.ModeWorkspaceWrite)
	request.RequestedConfig.Model, request.RequestedConfig.Effort = "anthropic/claude-sonnet", "high"
	request.PriorSession = &taskspec.PriorSession{Provider: oclaunch.Provider, ConversationID: ocfixture.Session, PredecessorTaskID: ocfixture.TaskID}
	acp, err := oclaunch.ACP.Requirements()
	if err != nil {
		t.Fatal(err)
	}
	arguments, err := ocargs.Run(request, oclaunch.ACP)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(acp.HelpArgs, []string{"acp"}) || len(acp.RequiredFlags) != 0 || !slices.Equal(arguments, []string{"acp"}) {
		t.Fatalf("ACP requirements=%+v argv=%q want help [acp], no flags, argv [acp]", acp, arguments)
	}
	if !slices.Equal(Description().Runtime.HelpArgs, acp.HelpArgs) || len(Description().Runtime.RequiredFlags) != 0 {
		t.Fatalf("description runtime=%+v want the current ACP dialect", Description().Runtime)
	}
}
