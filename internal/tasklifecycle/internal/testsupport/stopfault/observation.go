package stopfault

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Fault fails the barrier after a stop observation is linked.
type Fault struct {
	faultfixture.BaseFaultInjector
	stopDir string
	refused int
}

func (f *Fault) OnPostLinkDirBarrier(path string) error {
	if filepath.Dir(path) != f.stopDir {
		return nil
	}
	f.refused++
	return errors.New("injected stop observation barrier failure")
}

func New(dir string) *Fault   { return &Fault{stopDir: dir} }
func (f *Fault) Refused() int { return f.refused }
