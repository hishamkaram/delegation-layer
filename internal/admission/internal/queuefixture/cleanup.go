package queuefixture

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// receiptCleanupFault fails the receipt record's staged cleanup once, after
// the receipt has been linked: the receipt is published, its orphaned stage
// is not removed.
type ReceiptCleanupFault struct {
	faultfixture.BaseFaultInjector
	Failed bool
}

func (f *ReceiptCleanupFault) OnCleanupDestination(destination, _ string) error {
	if f.Failed || filepath.Base(destination) != "receipt.json" {
		return nil
	}
	f.Failed = true
	return errors.New("injected receipt stage cleanup failure")
}
