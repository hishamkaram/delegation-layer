//go:build linux

package cpuload

import (
	"sync"
	"sync/atomic"
)

// Load runs a cooperative busy loop. Join requests shutdown and waits for it.
type Load struct {
	stop    chan struct{}
	wg      sync.WaitGroup
	sink    atomic.Uint64
	started bool
	once    sync.Once
}

func New() *Load { return &Load{stop: make(chan struct{})} }

// Start launches one loop. One thread can use a 0.5 CPU quota up to its limit;
// several threads waste quota slices and reach it only about half of the time.
func (b *Load) Start() {
	if b.started {
		return
	}
	b.started = true
	b.wg.Go(b.spin)
}

func (b *Load) spin() {
	var n uint64
	for {
		select {
		case <-b.stop:
			b.sink.Add(n)
			return
		default:
		}
		for i := range uint64(50_000) {
			n += i
		}
	}
}

func (b *Load) Join() {
	b.once.Do(func() { close(b.stop) })
	b.wg.Wait()
}
