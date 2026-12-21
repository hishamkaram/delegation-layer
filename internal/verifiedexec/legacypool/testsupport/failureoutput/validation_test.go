package failureoutput

import (
	"strings"
	"testing"
)

// expectedFailureStdout is the stdout of a correct expected failure child,
// with extra lines appended after the closing FAIL.
func expectedFailureStdout(extra ...string) []byte {
	lines := append([]string{
		Joined,
		"--- FAIL: " + Child + " (0.62s)",
		"    " + childSource + ":579: " + intendedDiagnostic,
		"FAIL",
	}, extra...)
	return []byte(strings.Join(lines, "\n") + "\n")
}

// TestFailureChildValidatorCoverageSummary pins the one coverage line the
// validator allows: exactly one well-formed framework summary when the test
// binary is instrumented, none otherwise, and every strict rule still applies
// with it.
func TestFailureChildValidatorCoverageSummary(t *testing.T) {
	const summary = "coverage: 54.7% of statements"
	child := func(lines ...string) Outcome {
		return Outcome{Exit: 1, Stdout: expectedFailureStdout(lines...)}
	}
	for _, line := range []string{
		summary, "coverage: 0.0% of statements", "coverage: 100.0% of statements",
		summary + " in ./internal/verifiedexec/legacypool", summary + " in ./internal/verifiedexec/legacypool, ./internal/provider/ccr",
		"coverage: [no statements]",
	} {
		for _, mode := range []string{"set", "count", "atomic"} {
			t.Run("enabled "+mode+" accepts "+line, func(t *testing.T) {
				requireValidatorVerdict(t, child(line), mode, "")
			})
		}
		t.Run("disabled rejects "+line, func(t *testing.T) {
			requireValidatorVerdict(t, child(line), "", "1 coverage lines; want exactly 0")
		})
	}
	for _, test := range []struct {
		name      string
		coverMode string
		outcome   Outcome
		wantErr   string
	}{
		{"disabled without a summary", "", child(), ""},
		{"enabled without a summary", "set", child(), "0 coverage lines; want exactly 1"},
		{"enabled with a duplicate summary", "atomic", child(summary, summary), "2 coverage lines; want exactly 1"},
		{"enabled with a duplicate suffixed summary", "set", child(summary+" in ./a", summary+" in ./a"), "2 coverage lines; want exactly 1"},
		{"enabled with a duplicate empty selection", "set", child("coverage: [no statements]", "coverage: [no statements]"), "2 coverage lines; want exactly 1"},
		{"enabled with a summary and an empty selection", "set", child(summary, "coverage: [no statements]"), "2 coverage lines; want exactly 1"},
		{"enabled with an extra diagnostic", "set", child(summary, "    "+childSource+":580: "+ExtraError), "unrecognized output line"},
		{"enabled with an extra diagnostic after an empty selection", "set", child("coverage: [no statements]", "    "+childSource+":580: "+ExtraError), "unrecognized output line"},
		{"enabled with stderr", "set", Outcome{Exit: 1, Stdout: expectedFailureStdout(summary), Stderr: RaceReport + "\n"}, "stderr"},
		{"enabled with exit zero", "set", Outcome{Exit: 0, Stdout: expectedFailureStdout(summary)}, "exit status 0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireValidatorVerdict(t, test.outcome, test.coverMode, test.wantErr)
		})
	}
	for _, malformed := range []string{
		"coverage: 100.1% of statements", "coverage: -1.0% of statements", "coverage: +5.0% of statements", "coverage: NaN% of statements",
		"coverage: Inf% of statements", "coverage: 1e1% of statements", "coverage: 5.% of statements", "coverage: .5% of statements",
		"coverage: % of statements", "coverage: 54.7%", "coverage: 54.7% of statements of ./...", "coverage: 54.7% of statements extra",
		summary + " in", summary + " in ", summary + " in  ", summary + " in ./a ", summary + "in ./a", summary + " in ./a\r",
		"coverage: [no statements] in ./a", "coverage: [no statements]x", "coverage: [no statements", "coverage: [none]", "coverage:", "coverage: ",
	} {
		t.Run("malformed "+malformed, func(t *testing.T) {
			requireValidatorVerdict(t, child(malformed), "set", "unrecognized output line")
		})
	}
}

// requireValidatorVerdict requires Validate to accept outcome when
// wantErr is empty, and otherwise to reject it with an error holding wantErr.
func requireValidatorVerdict(t *testing.T, outcome Outcome, coverMode, wantErr string) {
	t.Helper()
	err := Validate(outcome, coverMode)
	switch {
	case wantErr == "" && err != nil:
		t.Fatalf("the validator rejected a correct child: %v", err)
	case wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)):
		t.Fatalf("the validator gave %v; want a rejection holding %q", err, wantErr)
	}
}
