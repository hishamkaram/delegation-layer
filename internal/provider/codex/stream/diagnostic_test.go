package stream

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

func TestStartupDiagnosticUsesOnlySealedFacts(t *testing.T) {
	for _, test := range []struct {
		name        string
		stdout      []byte
		exit        int
		invocation  string
		runnerError string
		want        string
	}{
		{name: "early exit", exit: 1, want: "provider_startup_failed"},
		{name: "zero exit", want: "invalid_output"},
		{name: "signal", exit: -1, want: "provider_failed"},
		{name: "runner error", exit: 1, runnerError: "runner failure", want: "provider_failed"},
		{name: "start failure", exit: 1, invocation: exitrecord.InvocationStartFailed, runnerError: "start failure", want: "provider_failed"},
		{name: "malformed nonempty", stdout: []byte("{"), exit: 1, want: "malformed_json"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stderr := &trackingEOFReader{data: []byte("private-token\nNot inside a trusted directory\n")}
			seal := cxfixture.Seal(test.stdout, nil)
			seal.ExitCode, seal.Error = test.exit, test.runnerError
			if test.invocation != "" {
				seal.InvocationState = test.invocation
			}
			var answer bytes.Buffer
			result, err := NewInterpreter().Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: test.stdout, StderrReader: stderr}, &answer)
			if err != nil || result.Verdict != task.VerdictRejected || len(result.Diagnostics) != 1 ||
				result.Diagnostics[0].Code != test.want || !stderr.eof || answer.Len() != 0 {
				t.Fatalf("result=%+v err=%v drained=%t", result, err, stderr.eof)
			}
			if bytes.Contains([]byte(result.Diagnostics[0].Message), []byte("private-token")) {
				t.Fatal("stderr leaked into diagnostic")
			}
			seal.Predicate = cxcontract.HistoricalV3ReferenceForMode(cxcontract.Mode)
			old, err := NewHistoricalV3Interpreter(cxcontract.Mode).Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: test.stdout}, &answer)
			if err != nil || len(old.Diagnostics) != 1 {
				t.Fatalf("historical diagnostic changed: %+v err=%v", old, err)
			}
			assertHistoricalStartupDiagnostic(t, seal, old.Diagnostics, result.Diagnostics, test.want)
		})
	}
	readErr := errors.New("stderr read failed")
	seal := cxfixture.AlteredSeal(nil, nil, func(seal *exitrecord.ProviderExitRecord) { seal.ExitCode = 1 })
	_, err := NewInterpreter().Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{StderrReader: &errorReader{err: readErr}}, &bytes.Buffer{})
	if !errors.Is(err, readErr) {
		t.Fatalf("lost stderr read error: %v", err)
	}
}

func assertHistoricalStartupDiagnostic(t *testing.T, seal exitrecord.ProviderExitRecord, old, current []outputdiagnostic.OutputDiagnostic, want string) {
	t.Helper()
	if want == "provider_startup_failed" {
		if old[0] != cxoutcome.Diagnostic(nil, cxoutcome.SealRefusal(seal)) {
			t.Fatalf("historical startup diagnostic changed: %+v", old)
		}
	} else if !reflect.DeepEqual(old, current) {
		t.Fatalf("historical diagnostic changed: old=%+v current=%+v", old, current)
	}
}

// A missing login leaves no structured output, so only the exact line Codex
// prints for it, together with an early exit, names that cause.
func TestMissingLoginIsNamedOnlyForAnEarlyExit(t *testing.T) {
	const line = "Error: Not logged in. Run `codex login` or set CODEX_API_KEY.\n"
	exited := func(seal *exitrecord.ProviderExitRecord) { seal.ExitCode = 1 }
	for _, test := range []struct {
		name   string
		stdout []byte
		stderr string
		alter  func(*exitrecord.ProviderExitRecord)
		want   string
	}{
		{name: "missing login", stderr: line, alter: exited, want: "provider_authentication_failed"},
		{name: "login text inside another line", stderr: "log: " + line, alter: exited, want: "provider_startup_failed"},
		{name: "structured output started", stdout: []byte("{"), stderr: line, alter: exited, want: "malformed_json"},
		{name: "signal", stderr: line, alter: func(seal *exitrecord.ProviderExitRecord) { seal.ExitCode = -1 }, want: "provider_failed"},
		{name: "runner error", stderr: line, alter: func(seal *exitrecord.ProviderExitRecord) { seal.ExitCode, seal.Error = 1, "runner failure" }, want: "provider_failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			seal := cxfixture.AlteredSeal(test.stdout, nil, test.alter)
			evidence := func() *cxfixture.Evidence {
				return &cxfixture.Evidence{Stdout: test.stdout, StderrReader: &trackingEOFReader{data: []byte(test.stderr)}}
			}
			result, err := NewInterpreter().Evaluate(predicate.Input{Seal: seal}, evidence(), &bytes.Buffer{})
			if err != nil || result.Verdict != task.VerdictRejected || len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != test.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if named := authdiagnostic.HasProviderAuthenticationFailure(result.Diagnostics); named != (test.want == "provider_authentication_failed") {
				t.Fatalf("diagnostics=%+v", result.Diagnostics)
			}
			seal.Predicate = cxcontract.HistoricalV4ReferenceForMode(cxcontract.Mode)
			recorded, err := NewHistoricalV4Interpreter(cxcontract.Mode).Evaluate(predicate.Input{Seal: seal}, evidence(), &bytes.Buffer{})
			want := test.want
			if want == "provider_authentication_failed" {
				want = "provider_startup_failed"
			}
			if err != nil || len(recorded.Diagnostics) != 1 || recorded.Diagnostics[0].Code != want {
				t.Fatalf("recorded result=%+v err=%v", recorded, err)
			}
		})
	}
}
