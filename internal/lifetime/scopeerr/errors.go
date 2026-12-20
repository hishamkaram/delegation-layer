package scopeerr

import (
	"errors"
)

// These identities are shared by the native backends and their evidence codecs.
var (
	ErrNilContext         = errors.New("lifetime: nil context")
	ErrInvalidRef         = errors.New("lifetime: invalid scope reference")
	ErrInvalidLaunchRef   = errors.New("lifetime: invalid launch reference")
	ErrUnsupported        = errors.New("lifetime: unsupported process scope")
	ErrUnverifiableLaunch = errors.New("lifetime: launch identity is stale or unverifiable")

	ErrClosed             = errors.New("lifetime: scope is closed")
	ErrScopeAbsent        = errors.New("lifetime: scope is absent")
	ErrScopeExists        = errors.New("lifetime: scope already exists")
	ErrNotEmpty           = errors.New("lifetime: scope is not empty")
	ErrConflictingSysProc = errors.New("lifetime: conflicting SysProcAttr")
)
