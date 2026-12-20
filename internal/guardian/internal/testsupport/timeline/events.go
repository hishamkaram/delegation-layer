package timeline

import (
	"sync"
	"time"
)

type Timeline struct {
	mu       sync.Mutex
	events   []string
	backoffs []time.Duration
}

func (t *Timeline) Add(event string) {
	t.mu.Lock()
	t.events = append(t.events, event)
	t.mu.Unlock()
}

func (t *Timeline) Snapshot() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.events...)
}

func (t *Timeline) AddBackoff(delay time.Duration) {
	t.mu.Lock()
	t.backoffs = append(t.backoffs, delay)
	t.mu.Unlock()
}

func (t *Timeline) BackoffSnapshot() []time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]time.Duration(nil), t.backoffs...)
}
