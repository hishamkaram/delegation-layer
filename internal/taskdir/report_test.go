package taskdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// The fixture's sealed answer is "answer\n". A report skips output that still
// has its recorded size, and only that: a report must never call output good
// when a cheap check already shows it is not, and inspections that act on a
// task or serve its bytes must still notice every change.
func TestReportSkipsOnlyOutputWithItsRecordedSizes(t *testing.T) {
	for name, tc := range map[string]changedOutput{
		"same size":     {change: rewriteOutput("raw/stdout", "ANSWER\n")},
		"longer":        {change: rewriteOutput("raw/stdout", "answer and more\n"), reportFault: true},
		"missing file":  {change: func(t *testing.T, dir string) { testassert.Must(t, os.Remove(filepath.Join(dir, "raw", "stdout"))) }, reportFault: true},
		"stderr filled": {change: rewriteOutput("raw/stderr", "late\n"), reportFault: true},
	} {
		t.Run(name+" sealed", func(t *testing.T) { tc.check(t, false) })
		t.Run(name+" finished", func(t *testing.T) { tc.check(t, true) })
	}
}

type changedOutput struct {
	change      func(t *testing.T, dir string)
	reportFault bool
}

func (c changedOutput) check(t *testing.T, finished bool) {
	t.Helper()
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	executionfixture.Seal(t, td)
	if finished {
		executionfixture.Collect(t, td.Collect)
	}
	c.change(t, td.Dir)
	if _, err := td.InspectContext(t.Context()); !prooferr.DecisionIs(err, task.ErrEvidenceFault) && !prooferr.DecisionIs(err, task.ErrInvariantFault) {
		t.Fatalf("full inspection of changed output = %v; want a fault", err)
	}
	report, err := td.ReportContext(t.Context())
	if c.reportFault {
		if err == nil || report.Terminal() {
			t.Fatalf("report on changed output = %+v, %v; want a fault and no outcome", report, err)
		}
		return
	}
	if err != nil || report.Terminal() != finished {
		t.Fatalf("report = %+v, %v; want finished=%v", report, err, finished)
	}
}

// Only the seal records output sizes. Without it a report reads the output.
func TestReportReadsOutputWhenNoRecordHasItsSizes(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	executionfixture.Seal(t, td)
	executionfixture.Collect(t, td.Collect)
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "provider.exit")))
	report, err := td.ReportContext(t.Context())
	if err != nil || !report.Terminal() {
		t.Fatalf("report without a seal = %+v, %v; want the outcome", report, err)
	}
	rewriteOutput("raw/stdout", "ANSWER\n")(t, td.Dir)
	if report, err = td.ReportContext(t.Context()); err == nil || report.Terminal() {
		t.Fatalf("report on changed output without a seal = %+v, %v; want a fault", report, err)
	}
}

func rewriteOutput(name, data string) func(*testing.T, string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		testassert.Must(t, os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600))
	}
}
