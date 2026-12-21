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
