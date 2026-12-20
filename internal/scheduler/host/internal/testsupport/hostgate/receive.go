// Package hostgate supplies bounded waits for host ownership tests.
package hostgate

import (
	"testing"
	"time"
)

func Receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for host ownership gate")
	}
	var zero T
	return zero
}
