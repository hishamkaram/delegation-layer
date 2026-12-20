package linkfault

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Outcome fails the post-link proof of outcome.json, so
// the outcome is visible but its publication is unproven.
type Outcome struct {
	faultfixture.BaseFaultInjector
	calls int
}

func (f *Outcome) OnPostLinkDirBarrier(destination string) error {
	if filepath.Base(destination) != "outcome.json" {
		return nil
	}
	f.calls++
	return errors.New("injected outcome publication proof failure")
}

func (f *Outcome) Calls() int { return f.calls }
