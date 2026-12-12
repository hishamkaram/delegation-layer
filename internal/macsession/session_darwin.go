//go:build darwin

package macsession

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	securityFramework = "/System/Library/Frameworks/Security.framework/Security"
	// callerSecuritySession is the AuthSession.h special value ((SecuritySessionId)-1)
	// that asks about the calling process's own session.
	callerSecuritySession uint32 = 0xFFFFFFFF
	errSessionSuccess     int32  = 0
)

const supported = true

var errNativeUnavailable = errors.New("security session native API unavailable")

// sessionGetInfo matches OSStatus SessionGetInfo(SecuritySessionId,
// SecuritySessionId *, SessionAttributeBits *): scalar uint32 arguments and
// result pointers, so no struct layout crosses the boundary.
type sessionGetInfo func(session uint32, sessionID *uint32, attributes *uint32) int32

type symbolLookup func(handle uintptr, name string) (uintptr, error)

type functionRegistrar func(target any, symbol uintptr)

var nativeSession = sync.OnceValues(loadNativeSession)

func loadNativeSession() (sessionGetInfo, error) {
	handle, err := purego.Dlopen(securityFramework, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, errors.Join(errNativeUnavailable, err)
	}
	// The framework stays loaded for the process lifetime; the bound function
	// is reused by later observations.
	return bindSessionGetInfo(handle, purego.Dlsym, purego.RegisterFunc)
}

func bindSessionGetInfo(handle uintptr, lookup symbolLookup, register functionRegistrar) (sessionGetInfo, error) {
	if handle == 0 || lookup == nil || register == nil {
		return nil, errNativeUnavailable
	}
	symbol, err := lookup(handle, "SessionGetInfo")
	if err != nil || symbol == 0 {
		return nil, errNativeUnavailable
	}
	var function sessionGetInfo
	register(&function, symbol)
	if function == nil {
		return nil, errNativeUnavailable
	}
	return function, nil
}

func current() Observation {
	function, err := nativeSession()
	if err != nil {
		return Observation{}
	}
	return observe(function)
}

func observe(function sessionGetInfo) Observation {
	var sessionID, attributes uint32
	if function(callerSecuritySession, &sessionID, &attributes) != errSessionSuccess {
		return Observation{}
	}
	return Observation{Available: true, SessionID: sessionID, Attributes: attributes}
}
