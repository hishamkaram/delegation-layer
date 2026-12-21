//go:build linux

package procfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

const (
	directoryBatch = 128
)

func Absent(err error) bool {
	return errors.Is(err, unix.ESRCH) || errors.Is(err, os.ErrNotExist)
}

func Inspect(pid int) (bool, bool, string, error) {
	if pid <= 0 {
		return false, false, "", fmt.Errorf("%w: invalid PID %d", scopeerr.ErrInvalidLaunchRef, pid)
	}
	data, err := os.ReadFile(path(pid))
	if Absent(err) {
		return false, false, "", nil
	}
	if err != nil {
		return false, false, "", fmt.Errorf("read /proc/%d/stat: %w", pid, err)
	}
	return procstat.Identity(data)
}

func LiveRecord(pid int) (procstat.Record, bool, error) {
	data, err := os.ReadFile(path(pid))
	if Absent(err) {
		return procstat.Record{}, false, nil
	}
	if err != nil {
		return procstat.Record{}, false, err
	}
	record, err := procstat.Parse(data)
	if err != nil {
		return procstat.Record{}, false, err
	}
	return record, !record.Zombie, nil
}

func Scan(ctx context.Context) ([]procstat.Record, error) {
	return scanEntries(ctx, readEntry)
}

func scanEntries(
	ctx context.Context,
	readEntry func(context.Context, int) (procstat.Record, bool, error),
) (entries []procstat.Record, resultErr error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if readEntry == nil {
		return nil, fmt.Errorf("%w: Linux process census reader is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	directory, err := os.Open("/proc")
	if err != nil {
		return nil, fmt.Errorf("inspect Linux process table: %w", err)
	}
	entries, resultErr = scanDirectory(ctx, readEntry, func() ([]string, error) {
		return directory.Readdirnames(directoryBatch)
	})
	if closeErr := directory.Close(); closeErr != nil {
		resultErr = errors.Join(resultErr, fmt.Errorf("close Linux process table: %w", closeErr))
	}
	return entries, resultErr
}

func scanDirectory(
	ctx context.Context,
	readEntry func(context.Context, int) (procstat.Record, bool, error),
	nextBatch func() ([]string, error),
) ([]procstat.Record, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if readEntry == nil || nextBatch == nil {
		return nil, fmt.Errorf("%w: Linux process census reader is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	result := make([]procstat.Record, 0)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		names, batchErr := nextBatch()
		if len(names) > 0 {
			batch, err := scanNames(ctx, names, readEntry)
			if err != nil {
				return nil, err
			}
			result = append(result, batch...)
		}
		if errors.Is(batchErr, io.EOF) {
			return result, nil
		}
		if batchErr != nil {
			return nil, fmt.Errorf("read Linux process table: %w", batchErr)
		}
	}
}

func scanNames(
	ctx context.Context,
	names []string,
	readEntry func(context.Context, int) (procstat.Record, bool, error),
) ([]procstat.Record, error) {
	if ctx == nil {
		return nil, scopeerr.ErrNilContext
	}
	if readEntry == nil {
		return nil, fmt.Errorf("%w: Linux process census reader is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	result := make([]procstat.Record, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pid, parseErr := strconv.Atoi(name)
		if parseErr != nil || pid <= 1 {
			continue
		}
		observed, observedPresent, observeErr := readEntry(ctx, pid)
		if observeErr != nil {
			return nil, observeErr
		}
		if observedPresent {
			result = append(result, observed)
		}
	}
	return result, nil
}

func readEntry(ctx context.Context, pid int) (procstat.Record, bool, error) {
	return readEntryWith(ctx, pid, os.ReadFile)
}

func readEntryWith(
	ctx context.Context,
	pid int,
	readFile func(string) ([]byte, error),
) (procstat.Record, bool, error) {
	if ctx == nil {
		return procstat.Record{}, false, scopeerr.ErrNilContext
	}
	if readFile == nil {
		return procstat.Record{}, false, fmt.Errorf("%w: Linux process identity reader is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	if err := ctx.Err(); err != nil {
		return procstat.Record{}, false, err
	}
	statPath := path(pid)
	data, err := readFile(statPath)
	if Absent(err) {
		return procstat.Record{}, false, nil
	}
	if err != nil {
		return procstat.Record{}, false, fmt.Errorf("read Linux process identity for PID %d: %w", pid, err)
	}
	record, err := procstat.Parse(data)
	if err != nil {
		return procstat.Record{}, false, fmt.Errorf("parse Linux process identity for PID %d: %w", pid, err)
	}
	if record.PID != pid {
		return procstat.Record{}, false, nil
	}
	if err = ctx.Err(); err != nil {
		return procstat.Record{}, false, err
	}
	return record, true, nil
}

func path(pid int) string { return "/proc/" + strconv.Itoa(pid) + "/stat" }
