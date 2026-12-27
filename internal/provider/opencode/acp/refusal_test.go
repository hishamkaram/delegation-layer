package acp

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
)

const (
	// acpCancelledSealError is the error a real run sealed when OpenCode 2.6.6
	// ended the turn after a refused permission.
	acpCancelledSealError = "native protocol did not complete: OpenCode ACP turn did not end successfully: stopReason cancelled"
	acpPrivateDetail      = "PRIVATE-CANARY"
)

// acpToolPermission is a permission request whose tool call has the given raw
// kind member. Every other provider-owned field carries acpPrivateDetail.
func acpToolPermission(id int, kindMember string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/request_permission","params":{"sessionId":%s,"toolCall":{"toolCallId":"call_%d","name":%s,"title":%s,%s"status":"pending","rawInput":{"command":%s}},"options":[{"optionId":"once","kind":"allow_once"},{"optionId":"reject","kind":"reject_once"}]}}`,
		id, acpQuote(acpRootSession), id, acpQuote(acpPrivateDetail), acpQuote(acpPrivateDetail), kindMember, acpQuote(acpPrivateDetail))
}

func acpKind(kind string) string { return `"kind":` + acpQuote(kind) + `,` }

// evaluateSealed interprets lines under version's interpreter after seal
// changed the clean exit record.
func evaluateSealed(t *testing.T, exchange acpExchange, selection acpSelection, lines []string, seal func(*exitrecord.ProviderExitRecord)) taskinterpretation.Interpretation {
	t.Helper()
	stdout := acpStdout(lines)
	input := acpInput(exchange, stdout)
	input.Seal.Predicate = acpReference(selection, exchange.mode)
	if seal != nil {
		seal(&input.Seal)
	}
	var answer bytes.Buffer
	result, err := acpInterpreter{mode: exchange.mode, selection: selection}.Evaluate(input, &ocfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict == task.VerdictRejected && answer.Len() != 0 {
		t.Fatalf("a rejected turn published %d answer bytes", answer.Len())
	}
	return result
}

func sealCancelledTurn(seal *exitrecord.ProviderExitRecord) { seal.Error = acpCancelledSealError }

func leadingDiagnostic(t *testing.T, result taskinterpretation.Interpretation) outputdiagnostic.OutputDiagnostic {
	t.Helper()
	if result.Verdict != task.VerdictRejected || len(result.Diagnostics) == 0 {
		t.Fatalf("verdict=%q diagnostics=%+v, want an explained rejection", result.Verdict, result.Diagnostics)
	}
	if err := outputdiagnostic.ValidateOutputDiagnostics(result.Diagnostics); err != nil {
		t.Fatal(err)
	}
	return result.Diagnostics[0]
}

// TestACPRefusedPermissionNamesTheRefusedAction covers every native tool kind
// and every unusable one. An unusable kind never becomes a protocol fault.
func TestACPRefusedPermissionNamesTheRefusedAction(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	setup, _ := exchange.setup()
	cases := map[string]struct{ member, action string }{
		"read":        {acpKind("read"), "read a file"},
		"edit":        {acpKind("edit"), "edit a file"},
		"delete":      {acpKind("delete"), "delete a file"},
		"move":        {acpKind("move"), "move a file"},
		"search":      {acpKind("search"), "search files"},
		"execute":     {acpKind("execute"), "run a command"},
		"fetch":       {acpKind("fetch"), "fetch from the network"},
		"think":       {acpKind("think"), "use a tool"},
		"switch mode": {acpKind("switch_mode"), "use a tool"},
		"other":       {acpKind("other"), "use a tool"},
		"unknown":     {acpKind(acpPrivateDetail), "use a tool"},
		"missing":     {"", "use a tool"},
		"null":        {`"kind":null,`, "use a tool"},
		"not text":    {`"kind":{"a":1},`, "use a tool"},
		"duplicated":  {acpKind("read") + acpKind("edit"), "use a tool"},
		"oversized":   {acpKind(strings.Repeat("x", 1<<16)), "use a tool"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			lines := exchange.stream("cancelled", acpRootChunk(acpRootSession, "partial"), acpToolPermission(0, testCase.member))
			driver := newACPDriver(t, exchange, nil)
			driver.start(acpTestBrief)
			driver.mustFeed(lines...)
			result := evaluateSealed(t, exchange, acpSelectFinalRun, lines, sealCancelledTurn)
			if want := outputcheck.ProviderFailed + ": seal_error: " + acpCancelledSealError; result.Refusal != want {
				t.Fatalf("refusal=%q want %q", result.Refusal, want)
			}
			diagnostic := leadingDiagnostic(t, result)
			line := len(setup) + 2
			offset := strings.Index(string(acpStdout(lines)), `{"jsonrpc":"2.0","id":0,"method":"session/request_permission"`)
			if diagnostic.Code != "permission_refused" || diagnostic.Event != uint64(line) || diagnostic.Offset != int64(offset) {
				t.Fatalf("diagnostic=%+v want permission_refused at line %d offset %d", diagnostic, line, offset)
			}
			for _, want := range []string{"permission to " + testCase.action + ".", fmt.Sprintf("line %d ", line), "deny"} {
				if !strings.Contains(diagnostic.Message, want) {
					t.Fatalf("message %q does not contain %q", diagnostic.Message, want)
				}
			}
			if strings.Contains(fmt.Sprintf("%+v", result.Diagnostics), acpPrivateDetail) {
				t.Fatalf("diagnostics copied provider text: %+v", result.Diagnostics)
			}
		})
	}
}

// TestACPSeveralRefusedPermissionsAreAllNamed keeps each distinct action once,
// in request order, and points at the first request. OpenCode 2.6.6 sends the
// permission requests of parallel tool calls before it ends the turn.
func TestACPSeveralRefusedPermissionsAreAllNamed(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	setup, _ := exchange.setup()
	request := func(kinds ...string) (lines []string) {
		for index, kind := range kinds {
			lines = append(lines, acpToolPermission(index, acpKind(kind)))
		}
		return lines
	}
	cases := map[string]struct {
		kinds []string
		want  string
	}{
		"parallel": {[]string{"read", "execute"}, "permission to read a file and run a command."},
		"repeated": {[]string{"execute", "read", "execute", "execute"}, "permission to run a command and read a file."},
		"every kind": {
			[]string{"read", "edit", "delete", "move", "search", "execute", "fetch", "other"},
			"permission to read a file, edit a file, delete a file, move a file, search files, run a command, fetch from the network and use a tool.",
		},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			diagnostic := leadingDiagnostic(t, evaluateSealed(t, exchange, acpSelectFinalRun, exchange.stream("cancelled", request(testCase.kinds...)...), sealCancelledTurn))
			if diagnostic.Code != "permission_refused" || !strings.Contains(diagnostic.Message, testCase.want) || diagnostic.Event != uint64(len(setup)+1) {
				t.Fatalf("diagnostic=%+v want %q at line %d", diagnostic, testCase.want, len(setup)+1)
			}
		})
	}
}

// TestACPRefusalDiagnosticRequiresOnlyTheRefusedTurn keeps the generic
// diagnostic, and every refusal text, whenever another cause is present.
func TestACPRefusalDiagnosticRequiresOnlyTheRefusedTurn(t *testing.T) {
	readOnly := acpExchange{mode: opconfig.ModeReadOnly}
	write := acpExchange{mode: opconfig.ModeWorkspaceWrite}
	refused := acpToolPermission(0, acpKind("read"))
	cancelled := readOnly.stream("cancelled", refused)
	sealError := func(text string) func(*exitrecord.ProviderExitRecord) {
		return func(seal *exitrecord.ProviderExitRecord) { seal.Error = text }
	}
	cases := map[string]struct {
		exchange  acpExchange
		selection acpSelection
		lines     []string
		seal      func(*exitrecord.ProviderExitRecord)
		code      string
	}{
		"clean seal":            {readOnly, acpSelectFinalRun, cancelled, nil, "permission_refused"},
		"no reject option":      {readOnly, acpSelectFinalRun, readOnly.stream("cancelled", acpPermissionRequest("0", acpRootSession, "allow_once")), sealCancelledTurn, "permission_refused"},
		"no request":            {readOnly, acpSelectFinalRun, readOnly.stream("cancelled"), sealCancelledTurn, "provider_failed"},
		"other stop reason":     {readOnly, acpSelectFinalRun, readOnly.stream("max_tokens", refused), sealError(strings.Replace(acpCancelledSealError, "cancelled", "max_tokens", 1)), "provider_failed"},
		"additional fault":      {readOnly, acpSelectFinalRun, cancelled, sealError(acpCancelledSealError + "\nwrite failed"), "provider_failed"},
		"output silence":        {readOnly, acpSelectFinalRun, cancelled, sealError("provider output silence timeout"), "provider_failed"},
		"nonzero exit":          {readOnly, acpSelectFinalRun, cancelled, func(seal *exitrecord.ProviderExitRecord) { sealCancelledTurn(seal); seal.ExitCode = 1 }, "provider_failed"},
		"late record":           {readOnly, acpSelectFinalRun, append(slices.Clone(cancelled), acpRootChunk(acpRootSession, "late")), nil, "invalid_output"},
		"allowed write request": {write, acpSelectFinalRun, write.stream("cancelled", refused), sealCancelledTurn, "provider_failed"},
		"acp-v1 record":         {readOnly, acpSelectWholeTurn, cancelled, sealCancelledTurn, "provider_failed"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			result := evaluateSealed(t, testCase.exchange, testCase.selection, testCase.lines, testCase.seal)
			if diagnostic := leadingDiagnostic(t, result); diagnostic.Code != testCase.code {
				t.Fatalf("refusal=%q diagnostic=%+v want %s", result.Refusal, diagnostic, testCase.code)
			}
		})
	}
}

// TestACPRefusedPermissionDoesNotRejectACompletedTurn keeps a turn that
// OpenCode finished after a refusal committed with its answer.
func TestACPRefusedPermissionDoesNotRejectACompletedTurn(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	stdout := acpStdout(exchange.stream("end_turn", acpToolPermission(0, acpKind("read")), acpRootChunk(acpRootSession, "DONE")))
	var answer bytes.Buffer
	result, err := NewInterpreter(exchange.mode).Evaluate(acpInput(exchange, stdout), &ocfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != "DONE" || len(result.Diagnostics) != 0 {
		t.Fatalf("err=%v verdict=%q answer=%q diagnostics=%+v", err, result.Verdict, answer.String(), result.Diagnostics)
	}
}
