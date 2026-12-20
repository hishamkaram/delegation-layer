//go:build linux

package cpustat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
)

// procStatFile is the fixed kernel file; no environment can redirect it.
const procStatFile = "/proc/stat"

const Unit = resourceadmission.CPUCounterTicks

// procStatLimit bounds the bytes read: the aggregate line is far smaller.
const procStatLimit = 4096

var errProcStat = errors.New("malformed /proc/stat aggregate cpu line")

// Read reads the aggregate cpu line of /proc/stat. It holds no state
// and takes no baseline; the checker pairs two readings. gopsutil's cpu
// package is not used on Linux because its import-time init reads the
// inherited HOST_PROC/stat before main.
func Read(context.Context) measurement.Reading[measurement.CPUCounters] {
	f, err := os.Open(procStatFile)
	if err != nil {
		return measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable)
	}
	reader := readProcStatCPU(f)
	if closeErr := f.Close(); closeErr != nil {
		return measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable)
	}
	return reader
}

// readProcStatCPU reads at most procStatLimit bytes and parses the first line.
func readProcStatCPU(r io.Reader) measurement.Reading[measurement.CPUCounters] {
	data, err := io.ReadAll(io.LimitReader(r, procStatLimit))
	if err != nil {
		return measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonUnreadable)
	}
	line, _, found := bytes.Cut(data, []byte("\n"))
	if !found {
		return measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonMalformed)
	}
	counters, err := parseProcStatCPU(string(line))
	if err != nil {
		return measurement.Unobserved[measurement.CPUCounters](resourceadmission.ReasonMalformed)
	}
	return measurement.Observed(counters)
}

// parseProcStatCPU parses "cpu user nice system idle iowait irq softirq
// steal ...". Guest and guest_nice are already counted in user and nice, so
// they are left out. Jiffies are not converted: busy/total ratios do not
// depend on the tick rate.
func parseProcStatCPU(line string) (measurement.CPUCounters, error) {
	fields := bytes.Fields([]byte(line))
	if len(fields) < 5 || string(fields[0]) != "cpu" {
		return measurement.CPUCounters{}, errProcStat
	}
	const exclusive = 8 // user nice system idle iowait irq softirq steal
	var values [exclusive]uint64
	for i := 0; i < exclusive && i+1 < len(fields); i++ {
		v, err := strconv.ParseUint(string(fields[i+1]), 10, 64)
		if err != nil {
			return measurement.CPUCounters{}, fmt.Errorf("%w: %w", errProcStat, err)
		}
		values[i] = v
	}
	if len(fields)-1 > exclusive {
		for _, extra := range fields[exclusive+1:] {
			if _, err := strconv.ParseUint(string(extra), 10, 64); err != nil {
				return measurement.CPUCounters{}, fmt.Errorf("%w: %w", errProcStat, err)
			}
		}
	}
	var total uint64
	for _, v := range values {
		if total > math.MaxUint64-v {
			return measurement.CPUCounters{}, fmt.Errorf("%w: overflow", errProcStat)
		}
		total += v
	}
	idle := values[3]
	iowait := values[4]
	if total == 0 {
		return measurement.CPUCounters{}, fmt.Errorf("%w: zero total", errProcStat)
	}
	return measurement.CPUCounters{Busy: float64(total - idle - iowait), Total: float64(total)}, nil
}
