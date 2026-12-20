package lifetimediag

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

type failingDiagnosticWriter struct{}

func (failingDiagnosticWriter) Write([]byte) (int, error) {
	return 0, errors.New("diagnostic sink closed")
}

// The production reporter names the stage cleanup cause on one private line
// without failing the lifetime, and keeps only a failed diagnostic write.
func TestLifetimeStageCleanupReporterWritesPrivateCauseLine(t *testing.T) {
	var stderr bytes.Buffer
	reporter := &StageReporter{stderr: &stderr}
	reporter.Report(fmt.Errorf("%w: %w", task.ErrStageCleanup, syscall.EIO))
	if reporter.err != nil {
		t.Fatalf("reporter error = %v, want none after a written diagnostic", reporter.err)
	}
	line := stderr.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, "lifetime guardian stage cleanup failed") ||
		!strings.Contains(line, "task.ErrStageCleanup") {
		t.Fatalf("diagnostic = %q, want one private line naming task.ErrStageCleanup", line)
	}

	failing := &StageReporter{stderr: failingDiagnosticWriter{}}
	failing.Report(task.ErrStageCleanup)
	if failing.err == nil {
		t.Fatal("reporter error = nil, want the failed diagnostic write")
	}
}
