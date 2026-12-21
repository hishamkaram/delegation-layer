package pidvacancy

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNonChildOccupyingPIDDoesNotProveExit(t *testing.T) {
	// A live replacement need not be our child. The test process itself is
	// a stable live non-child without creating a PID-reuse race in the test.
	if gone, err := probe(os.Getpid()); gone || !errors.Is(err, unix.ECHILD) {
		t.Fatalf("live non-child: gone=%t err=%v", gone, err)
	}
}

func TestOnlyTerminalChildReportsProveExit(t *testing.T) {
	for _, code := range []int32{1, 2, 3} {
		if !terminal(unix.Siginfo{Signo: int32(unix.SIGCHLD), Code: code}) {
			t.Fatalf("rejected exit code %d", code)
		}
	}
	for _, info := range []unix.Siginfo{
		{},
		{Signo: int32(unix.SIGCHLD), Code: 4}, // trapped
		{Signo: int32(unix.SIGCHLD), Code: 5}, // stopped
		{Signo: int32(unix.SIGCHLD), Code: 6}, // continued
		{Signo: int32(unix.SIGCHLD), Code: 1, Errno: int32(unix.EIO)},
		{Code: 1},
	} {
		if terminal(info) {
			t.Fatalf("accepted nonterminal or invalid report: %+v", info)
		}
	}
}
