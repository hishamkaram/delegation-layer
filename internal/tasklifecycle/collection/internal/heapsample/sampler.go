package heapsample

import (
	"runtime"
	"time"
)

// Sampler records the maximum runtime.MemStats.HeapAlloc seen at a fixed
// interval. It is a diagnostic only and is joined by Stop.
type Sampler struct {
	quit chan struct{}
	done chan struct{}
	peak uint64
}

func Start(interval time.Duration) *Sampler {
	sampler := &Sampler{quit: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(sampler.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var stats runtime.MemStats
		for {
			select {
			case <-sampler.quit:
				return
			case <-ticker.C:
				runtime.ReadMemStats(&stats)
				sampler.peak = max(sampler.peak, stats.HeapAlloc)
			}
		}
	}()
	return sampler
}

// Stop ends sampling, joins the sampler goroutine, and returns the peak. The
// quit channel is never replaced because the worker selects on it, so a repeat
// call sees it already closed. It is idempotent for its one calling goroutine,
// so a deferred call covers early failure.
func (s *Sampler) Stop() uint64 {
	select {
	case <-s.quit:
	default:
		close(s.quit)
	}
	<-s.done
	return s.peak
}
