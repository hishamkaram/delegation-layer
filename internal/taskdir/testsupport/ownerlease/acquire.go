// Package ownerlease protects fixture lifetime acquisitions through cleanup.
// It cannot import taskdir because the store's same-package tests use it too.
package ownerlease

import (
	"context"
	"errors"
	"testing"
)

type lease interface {
	CleanupPending() bool
	Release() error
}

// Acquire keeps the caller's normal release point. A failed acquisition can
// retain the maintenance lease, so settle it before the caller can unwind its
// store. Protect an early fixture exit while this test still owns a live lease.
// As with LifetimeOwnerLease, both methods must be safe on a nil result.
func Acquire[L lease](ctx context.Context, t testing.TB, acquire func(context.Context) (L, error)) (L, error) {
	t.Helper()
	held, err := acquire(ctx)
	if err != nil && held.CleanupPending() {
		if releaseErr := held.Release(); releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
	}
	if held.CleanupPending() {
		t.Cleanup(func() {
			if held.CleanupPending() {
				if releaseErr := held.Release(); releaseErr != nil {
					t.Error(releaseErr)
				}
			}
		})
	}
	return held, err
}
