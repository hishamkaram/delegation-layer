//go:build darwin

package macsession

import (
	"errors"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

func TestBindSessionGetInfoResolvesExactSymbol(t *testing.T) {
	var looked []string
	lookup := func(handle uintptr, name string) (uintptr, error) {
		if handle != 42 {
			t.Fatalf("lookup used handle %d", handle)
		}
		looked = append(looked, name)
		return 99, nil
	}
	register := func(target any, symbol uintptr) {
		if symbol != 99 {
			t.Fatalf("registered symbol %d", symbol)
		}
		function, ok := target.(*sessionGetInfo)
		if !ok {
			t.Fatalf("unexpected registration target %T", target)
		}
		*function = func(uint32, *uint32, *uint32) int32 { return 0 }
	}
	function, err := bindSessionGetInfo(42, lookup, register)
	if err != nil || function == nil {
		t.Fatalf("bind failed: %v", err)
	}
	if len(looked) != 1 || looked[0] != "SessionGetInfo" {
		t.Fatalf("looked up %v", looked)
	}
}

func TestBindSessionGetInfoRefusesMissingSymbol(t *testing.T) {
	register := func(any, uintptr) { t.Fatal("registered a missing symbol") }
	for _, lookup := range []symbolLookup{
		func(uintptr, string) (uintptr, error) { return 0, errors.New("absent") },
		func(uintptr, string) (uintptr, error) { return 0, nil },
	} {
		if _, err := bindSessionGetInfo(42, lookup, register); !errors.Is(err, errNativeUnavailable) {
			t.Fatalf("missing symbol error = %v", err)
		}
	}
	if _, err := bindSessionGetInfo(0, func(uintptr, string) (uintptr, error) { return 1, nil }, register); !errors.Is(err, errNativeUnavailable) {
		t.Fatalf("zero handle error = %v", err)
	}
}

func TestObserveAsksForCallerSessionAndMapsFailureToUnavailable(t *testing.T) {
	var asked uint32
	ok := observe(func(session uint32, id *uint32, attributes *uint32) int32 {
		asked = session
		*id, *attributes = 5, 0x30
		return 0
	})
	if asked != callerSecuritySession || ok != (Observation{Available: true, SessionID: 5, Attributes: 0x30}) {
		t.Fatalf("observe asked %#x and returned %+v", asked, ok)
	}
	failed := observe(func(_ uint32, id *uint32, attributes *uint32) int32 {
		*id, *attributes = 5, 0x10
		return -60500 // errSessionInvalidId
	})
	if failed != (Observation{}) {
		t.Fatalf("failed call produced %+v", failed)
	}
}

// auditinfoAddr mirrors <bsm/audit.h> struct auditinfo_addr on darwin.
type auditinfoAddr struct {
	auid     uint32
	mask     [2]uint32
	termPort int32
	termType uint32
	termAddr [4]uint32
	asid     int32
	flags    uint64
}

// auditSessionHasGraphicAccess is <bsm/audit_session.h> AU_SESSION_FLAG_HAS_GRAPHIC_ACCESS.
const auditSessionHasGraphicAccess = 0x0010

// TestCurrentAgreesWithKernelAuditSession checks the Security.framework
// observation against an independent oracle: the kernel audit session read
// through libSystem getaudit_addr.
func TestCurrentAgreesWithKernelAuditSession(t *testing.T) {
	symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, "getaudit_addr")
	if err != nil {
		t.Fatalf("getaudit_addr unavailable: %v", err)
	}
	var info auditinfoAddr
	if unsafe.Sizeof(info) != 48 {
		t.Fatalf("auditinfo_addr layout size %d", unsafe.Sizeof(info))
	}
	result, _, _ := purego.SyscallN(symbol, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if int32(result) != 0 {
		t.Fatalf("getaudit_addr returned %d", int32(result))
	}
	observed := Current()
	if !observed.Available {
		t.Fatal("SessionGetInfo observation unavailable on darwin")
	}
	if int64(observed.SessionID) != int64(info.asid) {
		t.Fatalf("session id %d, kernel asid %d", observed.SessionID, info.asid)
	}
	kernelGUI := info.flags&auditSessionHasGraphicAccess != 0
	if (observed.Status() == StatusGUI) != kernelGUI {
		t.Fatalf("status %q disagrees with kernel flags %#x", observed.Status(), info.flags)
	}
}
