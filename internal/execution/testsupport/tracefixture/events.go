package tracefixture

import (
	"sync"
	"testing"
)

type Log struct {
	mu    sync.Mutex
	names []string
}

func (e *Log) Add(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.names = append(e.names, name)
}

func (e *Log) Snapshot() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.names...)
}

func Index(t *testing.T, events []string, name string) int {
	t.Helper()
	for i, v := range events {
		if v == name {
			return i
		}
	}
	t.Fatalf("missing event %q: %v", name, events)
	return -1
}

func Order(t *testing.T, events []string, before, after string) {
	t.Helper()
	if Index(t, events, before) >= Index(t, events, after) {
		t.Fatalf("expected %s before %s: %v", before, after, events)
	}
}
