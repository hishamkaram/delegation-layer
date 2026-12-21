package ownerfixture

import (
	"sync"

	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
)

type Lease struct {
	timeline      *guardiantimeline.Timeline
	mu            sync.Mutex
	releases      int
	releaseErrors []error
}

func (o *Lease) Release() error {
	o.mu.Lock()
	o.releases++
	var err error
	if len(o.releaseErrors) > 0 {
		err = o.releaseErrors[0]
		o.releaseErrors = o.releaseErrors[1:]
	}
	o.mu.Unlock()
	o.timeline.Add("release")
	return err
}

func (o *Lease) SetReleaseErrors(errs []error) {
	o.mu.Lock()
	o.releaseErrors = append([]error(nil), errs...)
	o.mu.Unlock()
}

func New(timeline *guardiantimeline.Timeline, failures ...error) *Lease {
	return &Lease{timeline: timeline, releaseErrors: append([]error(nil), failures...)}
}

func (o *Lease) Releases() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.releases
}
