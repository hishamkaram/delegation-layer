package linkfault

import (
	"errors"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type Fault struct {
	faultfixture.BaseFaultInjector

	mu     sync.Mutex
	target string
	fired  bool
}

func (f *Fault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) != f.target {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fired {
		return nil
	}
	f.fired = true
	return errors.New("injected post-link lifetime worker failure")
}

func (f *Fault) DidFire() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fired
}

func New(target string) *Fault { return &Fault{target: target} }
