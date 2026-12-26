package interaction_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	cxargs "github.com/hishamkaram/delegation-layer/internal/provider/codex/arguments"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	cxstream "github.com/hishamkaram/delegation-layer/internal/provider/codex/stream"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestUnrestrictedExecUsesNativeFullAccessAndDistinctPredicate(t *testing.T) {
	request := cxprofile.Request()
	request.Mode = cxcontract.UnrestrictedMode
	request.RequestedConfig.Permission = cxcontract.UnrestrictedMode
	args, _, err := cxargs.ExecArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.Index(args, "--sandbox")
	if index < 0 || index+1 >= len(args) || args[index+1] != "danger-full-access" || !slices.Contains(args, `approval_policy="never"`) {
		t.Fatalf("wrong native permission argv: %q", args)
	}
	ref := cxstream.NewInterpreter(cxcontract.UnrestrictedMode).Reference()
	if ref.Mode != cxcontract.UnrestrictedMode || ref.Equal(cxcontract.WorkspaceWriteReference()) || !strings.Contains(cxcontract.ContractForMode(cxcontract.UnrestrictedMode), `"sandbox":"danger-full-access"`) {
		t.Fatal("unrestricted predicate relabeled a narrower contract")
	}
	if _, _, err = cxargs.LegacyExecArguments(request); err == nil {
		t.Fatal("unrestricted downgraded into legacy profile")
	}
}

func TestUnrestrictedInteractionRequiresNativeFullAccessBeforeStartingTurn(t *testing.T) {
	for _, revision := range cxinteraction.Revisions() {
		for _, resume := range []bool{false, true} {
			for _, sandbox := range []string{`{"type":"dangerFullAccess"}`, `{"type":"workspaceWrite"}`, `{}`, `null`} {
				t.Run(fmt.Sprintf("revision=%d/resume=%t/sandbox=%s", revision, resume, sandbox), func(t *testing.T) {
					p := unrestrictedAppServerSetup(t, revision, resume)
					assertUnrestrictedPolicyAcknowledgment(t, p, sandbox)
				})
			}
		}
	}
	if !slices.Contains(codex.Description().Interaction.SupportedModes, cxcontract.UnrestrictedMode) || !hasCodexInterpreter(cxinteraction.CurrentReference(cxcontract.UnrestrictedMode)) {
		t.Fatal("advertised interactive mode lacks its interpreter")
	}
}

func unrestrictedAppServerSetup(t *testing.T, revision cxinteraction.Revision, resume bool) exectransport.InteractionProtocol {
	t.Helper()
	r := cxprofile.Request()
	r.Mode = cxcontract.UnrestrictedMode
	r.RequestedConfig.Permission = cxcontract.UnrestrictedMode
	r.RequestedConfig.Interactive = true
	expected := tasksession.SessionExpectation{}
	if resume {
		expected = tasksession.SessionExpectation{Required: true, ID: cxfixture.ThreadID}
	}
	p, err := cxinteraction.NewProtocol(r, expected, nil, revision, startedIn(r.CanonicalCwd))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Start([]byte("literal brief")); err != nil {
		t.Fatal(err)
	}
	setup, err := receiveLive(p, `{"id":"delegate-init","result":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Sandbox  string `json:"sandbox"`
			Approval string `json:"approvalPolicy"`
			ThreadID string `json:"threadId"`
		} `json:"params"`
	}
	if len(setup.Outbound) != 2 || json.Unmarshal(setup.Outbound[1], &frame) != nil {
		t.Fatal("missing native thread setup")
	}
	method := "thread/start"
	if resume {
		method = "thread/resume"
	}
	if frame.Method != method || frame.Params.Sandbox != "danger-full-access" || frame.Params.Approval != "never" || resume && frame.Params.ThreadID != cxfixture.ThreadID {
		t.Fatalf("incorrect native contract: %+v", frame)
	}
	return p
}

func assertUnrestrictedPolicyAcknowledgment(t *testing.T, p exectransport.InteractionProtocol, sandbox string) {
	t.Helper()
	update, err := receiveLive(p, fmt.Sprintf(`{"id":"delegate-thread","result":{"thread":{"id":%q},"sandbox":%s,"cwd":%q}}`, cxfixture.ThreadID, sandbox, cxprofile.Request().CanonicalCwd))
	if sandbox != `{"type":"dangerFullAccess"}` {
		if !errors.Is(err, providerpermission.ErrUnsupportedPermission) || len(update.Outbound) != 0 {
			t.Fatal("started a model turn without full-access policy acknowledgment or lost typed refusal")
		}
		return
	}
	if err != nil || len(update.Outbound) != 1 || !strings.Contains(string(update.Outbound[0]), `"method":"turn/start"`) {
		t.Fatalf("supported native policy refused: %v", err)
	}
}
