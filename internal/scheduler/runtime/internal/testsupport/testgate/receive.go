package testgate

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(hanglimit.Duration):
		t.Fatal("timed out waiting for ownership gate")
	}
	var zero T
	return zero
}
