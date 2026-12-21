package operationtest

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// LinkedRecordFault fails after the named record is linked and its directory
// barrier is durable: an independent cleanup fault that the durable record
// must not hide. Run, when set, executes once at that point first.
type LinkedRecordFault struct {
	faultfixture.BaseFaultInjector
	Name string
	Run  func()
	Err  error
}

func (f *LinkedRecordFault) OnAfterLinkDirBarrier(destination string) error {
	if !strings.HasSuffix(destination, f.Name) {
		return nil
	}
	if run := f.Run; run != nil {
		f.Run = nil
		run()
	}
	return f.Err
}
