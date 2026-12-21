package prooffixture

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type AfterLink struct {
	faultfixture.BaseFaultInjector
	Target   string
	Injected error
	Fired    bool
}

func (f *AfterLink) OnAfterLinkDirBarrier(destination string) error {
	if destination == f.Target && !f.Fired {
		f.Fired = true
		return f.Injected
	}
	return nil
}
