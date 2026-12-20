package pueue

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"golang.org/x/sys/unix"
)

// ControlLease supplies inherited duplicates of an already-held lifecycle
// lease. The caller remains the authority that releases the original lease.
type ControlLease interface {
	DuplicateControlLeaseFiles() ([]*os.File, error)
}

type controlLeaseContextKey struct{}

type controlLeaseContext struct {
	locks []*bootstrapLock
	extra []ControlLease
}

// WithControlLease adds a caller-owned lease that must outlive a supervisor
// control mutation. The lease remains owned and released by its caller; the
// control owner receives only inherited duplicate descriptors.
func WithControlLease(ctx context.Context, lease ControlLease) context.Context {
	if ctx == nil || lease == nil {
		return ctx
	}
	current := controlLeaseContextFrom(ctx)
	next := &controlLeaseContext{locks: append([]*bootstrapLock(nil), current.locks...), extra: append([]ControlLease(nil), current.extra...)}
	next.extra = append(next.extra, lease)
	return context.WithValue(ctx, controlLeaseContextKey{}, next)
}

// withControlLockLease appends one already-held supervisor lock to the set an
// external command must inherit. Nested scopes compose; an inner queue lock
// must never replace an outer supervisor-generation lease.
func withControlLockLease(ctx context.Context, lock *bootstrapLock) context.Context {
	if ctx == nil || lock == nil {
		return ctx
	}
	current := controlLeaseContextFrom(ctx)
	next := &controlLeaseContext{locks: append([]*bootstrapLock(nil), current.locks...), extra: append([]ControlLease(nil), current.extra...)}
	for _, currentLock := range next.locks {
		if currentLock == lock {
			return ctx
		}
	}
	next.locks = append(next.locks, lock)
	return context.WithValue(ctx, controlLeaseContextKey{}, next)
}

func controlLeaseContextFrom(ctx context.Context) *controlLeaseContext {
	if ctx == nil {
		return &controlLeaseContext{}
	}
	value, ok := ctx.Value(controlLeaseContextKey{}).(*controlLeaseContext)
	if !ok || value == nil {
		return &controlLeaseContext{}
	}
	return value
}

func duplicateControlLeaseFiles(ctx context.Context) ([]*os.File, error) {
	leases := controlLeaseContextFrom(ctx)
	files := make([]*os.File, 0, len(leases.locks)+len(leases.extra)*2)
	for _, lock := range leases.locks {
		file, err := lock.duplicateForControlOwner()
		if err != nil {
			return nil, errors.Join(err, privatepath.CloseFiles(files))
		}
		files = append(files, file)
	}
	for _, lease := range leases.extra {
		duplicates, err := lease.DuplicateControlLeaseFiles()
		if err != nil {
			return nil, errors.Join(err, privatepath.CloseFiles(files))
		}
		files = append(files, duplicates...)
	}
	return files, nil
}

func duplicateCloseOnExec(file *os.File, name string) (*os.File, error) {
	if file == nil {
		return nil, os.ErrInvalid
	}
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	duplicate := os.NewFile(uintptr(fd), name)
	if duplicate == nil {
		return nil, unix.Close(fd)
	}
	return duplicate, nil
}
