//go:build darwin

package darwinproc

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// libSystem owns the process-info ABI. Resolve its wrapper once so every
// identity read and audit-token signal uses the same immutable binding.
var darwinProcInfoSymbol, darwinProcInfoSymbolErr = purego.Dlsym(purego.RTLD_DEFAULT, "__proc_info")

// Native calls the shared libSystem wrapper for identity reads and audit-token signals.
func Native(callNum int32, pid int32, flavor uint32, arg uint64, buffer []byte) (int, error) {
	if len(buffer) > int(^uint32(0)>>1) {
		return -1, fmt.Errorf("%w: Darwin proc_info buffer is too large", scopeerr.ErrInvalidLaunchRef)
	}
	if darwinProcInfoSymbolErr != nil {
		return -1, fmt.Errorf("%w: Darwin libSystem proc_info wrapper is unavailable: %w", scopeerr.ErrUnverifiableLaunch, darwinProcInfoSymbolErr)
	}
	if darwinProcInfoSymbol == 0 {
		return -1, fmt.Errorf("%w: Darwin libSystem proc_info wrapper has no address", scopeerr.ErrUnverifiableLaunch)
	}
	var bufferPointer uintptr
	if len(buffer) > 0 {
		bufferPointer = uintptr(unsafe.Pointer(&buffer[0]))
	}
	result, _, errno := purego.SyscallN(
		darwinProcInfoSymbol,
		uintptr(callNum),
		uintptr(pid),
		uintptr(flavor),
		uintptr(arg),
		bufferPointer,
		uintptr(len(buffer)),
	)
	returned := int(int32(result))
	if returned != -1 {
		return returned, nil
	}
	nativeErrno := darwinProcInfoErrno(errno)
	if nativeErrno == 0 {
		return -1, fmt.Errorf("%w: Darwin libSystem proc_info failed without errno", scopeerr.ErrUnverifiableLaunch)
	}
	return -1, nativeErrno
}

// purego stores Darwin's int errno in the low word of a uintptr-sized return
// slot. The upper word is unspecified and must not become part of Errno.
func darwinProcInfoErrno(value uintptr) syscall.Errno {
	return syscall.Errno(uint32(value))
}
