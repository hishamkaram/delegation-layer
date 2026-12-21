//go:build linux

package procfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/procstat"
	"golang.org/x/sys/unix"
)

func TestLinuxProcessTopologyEntryReadsOnlyStat(t *testing.T) {
	var paths []string
	entry, present, err := readEntryWith(t.Context(), 42, func(path string) ([]byte, error) {
		paths = append(paths, path)
		return linuxProcessStatFixture(42, 10, 42, 42, "12345"), nil
	})
	if err != nil || !present {
		t.Fatalf("topology entry = present:%t err:%v", present, err)
	}
	if len(paths) != 1 || paths[0] != "/proc/42/stat" {
		t.Fatalf("topology reads = %#v, want only /proc/42/stat", paths)
	}
	if entry.PID != 42 || entry.ParentPID != 10 || entry.StartToken != "linux:12345" {
		t.Fatalf("topology snapshot = %#v", entry)
	}
}

func TestLinuxProcessDirectoryChecksContextBetweenBatches(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	batches := 0
	_, err := scanDirectory(ctx, func(context.Context, int) (procstat.Record, bool, error) {
		cancel()
		return procstat.Record{}, false, nil
	}, func() ([]string, error) {
		batches++
		if batches == 1 {
			return []string{"42"}, nil
		}
		return nil, io.EOF
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("directory scan error = %v, want context.Canceled", err)
	}
	if batches != 1 {
		t.Fatalf("directory batches = %d, want 1", batches)
	}
}

func linuxProcessStatFixture(pid, parentPID, pgid, sessionID int, startToken string) []byte {
	fields := []string{"S", strconv.Itoa(parentPID), strconv.Itoa(pgid), strconv.Itoa(sessionID)}
	for len(fields) < 19 {
		fields = append(fields, "0")
	}
	fields = append(fields, startToken)
	return []byte(strconv.Itoa(pid) + " (worker) " + strings.Join(fields, " "))
}

func TestLinuxProcessAbsentError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "wrapped ESRCH", err: fmt.Errorf("inspect process: %w", unix.ESRCH), want: true},
		{name: "wrapped not-exist", err: fmt.Errorf("inspect process: %w", os.ErrNotExist), want: true},
		{name: "other error", err: fmt.Errorf("inspect process: %w", unix.EPERM), want: false},
		{name: "nil", err: nil, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := Absent(test.err); got != test.want {
				t.Fatalf("Absent(%v) = %t, want %t", test.err, got, test.want)
			}
		})
	}
}
