//go:build linux

package cpustat

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/hostcpu"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

const realisticStat = "cpu  4705 150 1120 16250 520 30 45 10 99 7\ncpu0 1 2 3 4 5 6 7 8 9 10\n"

func TestParseProcStatCPUSumsExclusiveStatesAndExcludesGuest(t *testing.T) {
	got, err := parseProcStatCPU("cpu  4705 150 1120 16250 520 30 45 10 99 7")
	if err != nil {
		t.Fatal(err)
	}
	// total = 4705+150+1120+16250+520+30+45+10; busy drops idle and iowait.
	want := measurement.CPUCounters{Busy: 4705 + 150 + 1120 + 30 + 45 + 10, Total: 22830}
	if got != want {
		t.Fatalf("counters = %+v, want %+v", got, want)
	}
}

func TestParseProcStatCPUAcceptsOldKernelsWithFourFields(t *testing.T) {
	got, err := parseProcStatCPU("cpu 10 0 5 85")
	if err != nil || got != (measurement.CPUCounters{Busy: 15, Total: 100}) {
		t.Fatalf("counters = %+v err = %v", got, err)
	}
}

func TestParseProcStatCPURejectsInvalidLines(t *testing.T) {
	cases := map[string]string{
		"per-cpu line":     "cpu0 1 2 3 4 5 6 7 8",
		"empty":            "",
		"too few fields":   "cpu 1 2 3",
		"missing fields":   "cpu",
		"non numeric":      "cpu 1 2 x 4",
		"negative":         "cpu 1 -2 3 4",
		"fractional":       "cpu 1 2.5 3 4",
		"hex":              "cpu 0x1 2 3 4",
		"bad extra field":  "cpu 1 2 3 4 5 6 7 8 9 z",
		"zero total":       "cpu 0 0 0 0 0 0 0 0",
		"overflow":         "cpu 18446744073709551615 1 0 0",
		"beyond uint64":    "cpu 18446744073709551616 1 1 1",
		"other prefix":     "cpux 1 2 3 4",
		"wrong first word": "intr 1 2 3 4 5",
	}
	for name, line := range cases {
		if _, err := parseProcStatCPU(line); !errors.Is(err, errProcStat) {
			t.Errorf("%s: err = %v, want a malformed aggregate error", name, err)
		}
	}
}

func TestReadProcStatCPUReadsOnlyTheFirstLine(t *testing.T) {
	got := readProcStatCPU(strings.NewReader(realisticStat))
	if !got.OK || got.Value.Total != 22830 {
		t.Fatalf("reading = %+v", got)
	}
}

type countingReader struct {
	remaining int
	read      int
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p), c.remaining)
	for i := range p[:n] {
		p[i] = 'x'
	}
	c.remaining -= n
	c.read += n
	return n, nil
}

func TestReadProcStatCPUIsBounded(t *testing.T) {
	r := &countingReader{remaining: 1 << 30}
	got := readProcStatCPU(r)
	if got.OK || got.Failure() != resourceadmission.ReasonMalformed {
		t.Fatalf("reading = %+v, want malformed for an unterminated huge line", got)
	}
	if r.read > procStatLimit {
		t.Fatalf("read %d bytes, want at most %d", r.read, procStatLimit)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestReadProcStatCPUFailuresAreUnavailableNotZero(t *testing.T) {
	if got := readProcStatCPU(failingReader{}); got.OK || got.Failure() != resourceadmission.ReasonUnreadable {
		t.Fatalf("reading = %+v, want unreadable", got)
	}
	if got := readProcStatCPU(strings.NewReader("cpu 1 2 3 4")); got.OK {
		t.Fatalf("reading = %+v, want malformed without a newline", got)
	}
	if got := readProcStatCPU(strings.NewReader("cpu 0 0 0 0\n")); got.OK {
		t.Fatalf("reading = %+v, want unavailable for a zero total", got)
	}
}

func TestProcStatCounterRegressionIsUnknownThroughPolicy(t *testing.T) {
	first := readProcStatCPU(strings.NewReader("cpu 100 0 100 800 0 0 0 0\n"))
	second := readProcStatCPU(strings.NewReader("cpu 50 0 50 800 0 0 0 0\n"))
	if got := hostcpu.Evaluate(first, second).Outcome; got.Reason != resourceadmission.ReasonCounterReset {
		t.Fatalf("outcome = %+v, want counter_reset", got)
	}
	busier := readProcStatCPU(strings.NewReader("cpu 195 0 100 805 0 0 0 0\n"))
	if got := hostcpu.Evaluate(first, busier).Outcome; got.State != verdict.StateHot {
		t.Fatalf("outcome = %+v, want hot at 195/200 busy", got)
	}
}

func TestReadHostCPUIgnoresInheritedHostProc(t *testing.T) {
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "stat"), []byte("cpu 1 0 1 1 0 0 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOST_PROC", fake)
	t.Setenv("HOST_SYS", fake)
	got := Read(context.Background())
	if !got.OK {
		t.Fatalf("host cpu unavailable: %s", got.Failure())
	}
	if got.Value.Total <= 3 {
		t.Fatalf("total = %v, want the real /proc/stat and not the inherited fake host", got.Value.Total)
	}
}

func TestReadHostCPUAdvances(t *testing.T) {
	first := Read(context.Background())
	second := Read(context.Background())
	if !first.OK || !second.OK {
		t.Fatalf("host cpu unavailable: %s %s", first.Failure(), second.Failure())
	}
	if second.Value.Total < first.Value.Total || second.Value.Busy < first.Value.Busy {
		t.Fatalf("counters went backwards: %+v then %+v", first.Value, second.Value)
	}
}
