package retirementfault

import (
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
)

// Persistent injects failures at retirement-only steps and at the
// retirement record's link.
type Persistent struct {
	faultfixture.BaseFaultInjector
	mu         sync.Mutex
	LinkErr    error
	RenameErr  error
	Barrier    string
	BarrierErr error
	ReclaimErr error
}

func (f *Persistent) OnLink(_, destination string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.LinkErr != nil && filepath.Base(filepath.Dir(destination)) == retentionpath.IDs {
		return f.LinkErr
	}
	return nil
}

func (f *Persistent) OnRetirementRename(string, string) error { return f.RenameErr }
func (f *Persistent) OnRetirementBarrier(directory string) error {
	if f.BarrierErr != nil && directory == f.Barrier {
		return f.BarrierErr
	}
	return nil
}
func (f *Persistent) OnRetirementReclaim(string) error { return f.ReclaimErr }
