package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestUnrestrictedExecUsesNativeFullAccessAndDistinctPredicate(t *testing.T) {
	request := profileRequest()
	request.Mode = UnrestrictedMode
	request.RequestedConfig.Permission = UnrestrictedMode
	args, _, err := execArguments(request)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.Index(args, "--sandbox")
	if index < 0 || index+1 >= len(args) || args[index+1] != "danger-full-access" || !slices.Contains(args, `approval_policy="never"`) {
		t.Fatalf("wrong native permission argv: %q", args)
	}
	ref := NewInterpreter(UnrestrictedMode).Reference()
	if ref.Mode != UnrestrictedMode || ref.Equal(WorkspaceWriteReference()) || !strings.Contains(ContractForMode(UnrestrictedMode), `"sandbox":"danger-full-access"`) {
		t.Fatal("unrestricted predicate relabeled a narrower contract")
	}
	if _, _, err = legacyExecArguments(request); err == nil {
		t.Fatal("unrestricted downgraded into legacy profile")
	}
}

func TestUnrestrictedInteractionRequiresNativeFullAccessBeforeStartingTurn(t *testing.T) {
	for _, resume := range []bool{false, true} {
		for _, policy := range []string{"dangerFullAccess", "workspaceWrite", ""} {
			t.Run(fmt.Sprintf("resume=%t/policy=%s", resume, policy), func(t *testing.T) {
				p := unrestrictedAppServerSetup(t, resume)
				assertUnrestrictedPolicyAcknowledgment(t, p, policy)
			})
		}
	}
	if !slices.Contains(Description().Interaction.SupportedModes, UnrestrictedMode) || !hasCodexInterpreter(interactionReference(UnrestrictedMode)) {
		t.Fatal("advertised interactive mode lacks its interpreter")
	}
}

func unrestrictedAppServerSetup(t *testing.T, resume bool) execution.InteractionProtocol {
	t.Helper()
	r := profileRequest()
	r.Mode = UnrestrictedMode
	r.RequestedConfig.Permission = UnrestrictedMode
	r.RequestedConfig.Interactive = true
	expected := task.SessionExpectation{}
	if resume {
		expected = task.SessionExpectation{Required: true, ID: testThreadID}
	}
	p, err := newAppServerProtocol(r, expected, nil, interactionCurrent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Start([]byte("literal brief")); err != nil {
		t.Fatal(err)
	}
	setup, err := p.Receive([]byte(`{"id":"delegate-init","result":{}}`))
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
	if frame.Method != method || frame.Params.Sandbox != "danger-full-access" || frame.Params.Approval != "never" || resume && frame.Params.ThreadID != testThreadID {
		t.Fatalf("incorrect native contract: %+v", frame)
	}
	return p
}

func assertUnrestrictedPolicyAcknowledgment(t *testing.T, p execution.InteractionProtocol, policy string) {
	t.Helper()
	update, err := p.Receive([]byte(fmt.Sprintf(`{"id":"delegate-thread","result":{"thread":{"id":%q},"sandbox":{"type":%q}}}`, testThreadID, policy)))
	if policy != "dangerFullAccess" {
		if !errors.Is(err, commonprovider.ErrUnsupportedPermission) || len(update.Outbound) != 0 {
			t.Fatal("started a model turn without full-access policy acknowledgment or lost typed refusal")
		}
		return
	}
	if err != nil || len(update.Outbound) != 1 || !strings.Contains(string(update.Outbound[0]), `"method":"turn/start"`) {
		t.Fatalf("supported native policy refused: %v", err)
	}
}
