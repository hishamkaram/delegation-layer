package credential

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/credentialfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestCredentialFailureUsesSealedExitContract(t *testing.T) {
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			interpreter, err := New(ccrcontract.Reference(mode), ccrcontract.ModeledReference(mode))
			if err != nil {
				t.Fatal(err)
			}
			input, raw := credentialfixture.Input(t, interpreter.Reference(), 77, "", "private native diagnostic")
			var answer bytes.Buffer
			result, err := interpreter.Evaluate(input, raw, &answer)
			if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != RefusalAuthenticationUnavailable {
				t.Fatalf("credential failure = %+v, %v", result, err)
			}
			if result.Session != nil || answer.Len() != 0 || len(result.Diagnostics) != 1 ||
				result.Diagnostics[0].Code != RefusalAuthenticationUnavailable ||
				strings.Contains(result.Diagnostics[0].Message, "private") {
				t.Fatalf("credential failure exposed a session, answer, or native diagnostic: %+v", result)
			}
			if err := taskinterpretation.ValidateInterpretation(result); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCredentialFailureDoesNotMaskOtherFailures(t *testing.T) {
	interpreter, err := New(ccrcontract.Reference(config.ModeReadOnly), ccrcontract.ModeledReference(config.ModeReadOnly))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		code   int
		stdout string
		state  string
		error  string
	}{
		{name: "ordinary failure with auth text", code: 1},
		{name: "conflicting stdout", code: 77, stdout: "{}\n"},
		{name: "whitespace stdout", code: 77, stdout: "\n"},
		{name: "start failure", code: 77, state: exitrecord.InvocationStartFailed, error: "start failed"},
		{name: "seal failure", code: 77, error: "capture incomplete"},
		{name: "empty success", code: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			input, raw := credentialfixture.Input(t, interpreter.Reference(), test.code, test.stdout, "authentication failed")
			input.Seal.Error = test.error
			if test.state != "" {
				input.Seal.InvocationState = test.state
			}
			var answer bytes.Buffer
			result, err := interpreter.Evaluate(input, raw, &answer)
			if err != nil || result.Verdict != task.VerdictRejected || result.Refusal == RefusalAuthenticationUnavailable || answer.Len() != 0 {
				t.Fatalf("other failure = %+v, %v", result, err)
			}
		})
	}
}

func TestCredentialInterpreterPreservesSuccessfulClaudeStream(t *testing.T) {
	interpreter, err := New(ccrcontract.Reference(config.ModeReadOnly), ccrcontract.ModeledReference(config.ModeReadOnly))
	if err != nil {
		t.Fatal(err)
	}
	session := "123e4567-e89b-12d3-a456-426614174000"
	stdout := fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"claude_code_version":"fixture","apiKeySource":"none","cwd":"/workspace","tools":["Read","Glob","Grep"],"mcp_servers":[],"model":"fixture","permissionMode":"plan"}`+"\n"+
		`{"type":"result","subtype":"success","is_error":false,"result":"answer","stop_reason":"end_turn","session_id":%q,"duration_ms":1,"num_turns":1}`, session, session)
	input, raw := credentialfixture.Input(t, interpreter.Reference(), 0, stdout, "")
	input.ExpectedSession = tasksession.SessionExpectation{Required: true, ID: session}
	var answer bytes.Buffer
	result, err := interpreter.Evaluate(input, raw, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != "answer" ||
		result.Session == nil || result.Session.Provider != ccrcontract.Provider || result.Session.ConversationID != session {
		t.Fatalf("success was not preserved: %+v, answer=%q, error=%v", result, answer.String(), err)
	}
}

func TestCredentialFailureKeepsEvidenceAndIdentityFaultsOperational(t *testing.T) {
	interpreter, err := New(ccrcontract.Reference(config.ModeReadOnly), ccrcontract.ModeledReference(config.ModeReadOnly))
	if err != nil {
		t.Fatal(err)
	}
	input, raw := credentialfixture.Input(t, interpreter.Reference(), 77, "", "")
	readError := errors.New("sealed evidence read failed")
	raw.ReadError = readError
	if _, err := interpreter.Evaluate(input, raw, io.Discard); !errors.Is(err, readError) {
		t.Fatalf("read fault became a credential result: %v", err)
	}
	raw.ReadError = nil
	input.Seal.Predicate = ccrcontract.PreviousReference(config.ModeReadOnly)
	if _, err := interpreter.Evaluate(input, raw, io.Discard); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("predicate identity fault became a credential result: %v", err)
	}
}
