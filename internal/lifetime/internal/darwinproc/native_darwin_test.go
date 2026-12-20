//go:build darwin

package darwinproc

import (
	"syscall"
	"testing"
)

func TestDarwinProcInfoErrnoUsesLowWord(t *testing.T) {
	const raw = uintptr(0x6d88400000000003)
	if got := darwinProcInfoErrno(raw); got != syscall.ESRCH {
		t.Fatalf("Darwin proc_info errno = %v, want ESRCH", got)
	}
}
