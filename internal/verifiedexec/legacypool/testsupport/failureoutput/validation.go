package failureoutput

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	Child      = "TestPoolReleaseFailureCleanupChild"
	ExtraError = "extra cleanup error after the join marker"
	RaceReport = "WARNING: DATA RACE"
	// Joined is printed by the child's cleanup probe only when
	// every started call has been joined while the fixture still exists.
	Joined      = "custody-release-group: every started call joined before fixture deletion"
	childSource = "concurrency_test.go"
)

var ErrSentinel = errors.New("sentinel result of the unparked caller")

// intendedDiagnostic is the one diagnostic the expected failure child's
// requireNext prints for its sentinel result.
var intendedDiagnostic = fmt.Sprintf("the unparked caller (caller 1) returned %v; want nil", ErrSentinel)

type Outcome struct {
	Exit   int
	Stdout []byte
	Stderr string
}

// Validate requires exactly the output of the expected failure
// child, a Go 1.27 test binary run without -v: exit status 1, an empty stderr,
// and only these lines, each once: the join marker, the "--- FAIL" header with
// a duration, the intended diagnostic from the concurrent release fixture with a line number, and the
// closing FAIL. When coverMode is not empty the instrumented child also prints
// exactly one framework coverage summary; when it is empty that line is as
// unexpected as any other. Any other line, including a second diagnostic, is an
// error.
func Validate(outcome Outcome, coverMode string) error {
	if outcome.Exit != 1 {
		return fmt.Errorf("exit status %d; want exactly 1", outcome.Exit)
	}
	if outcome.Stderr != "" {
		return fmt.Errorf("stderr %q; want it empty", outcome.Stderr)
	}
	seen := map[string]int{}
	for _, line := range strings.Split(strings.TrimSuffix(string(outcome.Stdout), "\n"), "\n") {
		kind, ok := failureChildLineKind(line)
		if !ok {
			return fmt.Errorf("unrecognized output line %q", line)
		}
		seen[kind]++
	}
	wantCoverage := 0
	if coverMode != "" {
		wantCoverage = 1
	}
	for kind, want := range map[string]int{"marker": 1, "header": 1, "diagnostic": 1, "closing": 1, "coverage": wantCoverage} {
		if seen[kind] != want {
			return fmt.Errorf("%d %s lines; want exactly %d", seen[kind], kind, want)
		}
	}
	return nil
}

func failureChildLineKind(line string) (kind string, ok bool) {
	if line == Joined {
		return "marker", true
	}
	if line == "FAIL" {
		return "closing", true
	}
	if summary, found := strings.CutPrefix(line, "coverage: "); found {
		return "coverage", isCoverageSummary(summary)
	}
	if duration, found := strings.CutPrefix(line, "--- FAIL: "+Child+" ("); found {
		seconds, found := strings.CutSuffix(duration, "s)")
		_, parseErr := strconv.ParseFloat(seconds, 64)
		return "header", found && parseErr == nil
	}
	if rest, found := strings.CutPrefix(line, "    "+childSource+":"); found {
		number, message, found := strings.Cut(rest, ": ")
		_, parseErr := strconv.Atoi(number)
		return "diagnostic", found && parseErr == nil && message == intendedDiagnostic
	}
	return "", false
}

// isCoverageSummary reports whether summary, the text after "coverage: ", is
// one of the two forms the Go 1.27 framework prints (internal/coverage/cformat
// EmitPercent): "N% of statements" with an optional " in <patterns>" suffix
// that -coverpkg adds, or "[no statements]" for an empty selection. The suffix
// must hold a nonempty pattern list with no surrounding blanks.
func isCoverageSummary(summary string) bool {
	if summary == "[no statements]" {
		return true
	}
	percent, suffix, found := strings.Cut(summary, "% of statements")
	if !found || !isCoveragePercent(percent) {
		return false
	}
	if suffix == "" {
		return true
	}
	patterns, found := strings.CutPrefix(suffix, " in ")
	return found && patterns != "" && strings.TrimSpace(patterns) == patterns
}

// isCoveragePercent reports whether text is plain decimal digits with at most
// one inner point and a value from 0 to 100, the shape of the framework's
// "%.1f" percentage. ParseFloat alone would also accept signs, exponents, NaN
// and Inf.
func isCoveragePercent(text string) bool {
	const digits = "0123456789"
	whole, fraction, hasPoint := strings.Cut(text, ".")
	if whole == "" || strings.Trim(whole, digits) != "" {
		return false
	}
	if hasPoint && (fraction == "" || strings.Trim(fraction, digits) != "") {
		return false
	}
	value, err := strconv.ParseFloat(text, 64)
	return err == nil && value >= 0 && value <= 100
}
