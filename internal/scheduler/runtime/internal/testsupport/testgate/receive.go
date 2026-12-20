package testgate

import (
	"testing"
	"time"
)

func Receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for ownership gate")
	}
	var zero T
	return zero
}
