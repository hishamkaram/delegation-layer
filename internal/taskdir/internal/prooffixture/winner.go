package prooffixture

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// WinnerFault fails the directory barrier that acknowledges an existing
// create-once winner.
type WinnerFault struct {
	faultfixture.BaseFaultInjector
	acknowledged int
}

func (f *WinnerFault) OnPostLinkDirBarrier(string) error {
	f.acknowledged++
	return errors.New("injected winner acknowledgement failure")
}

func RequireUnproven(t *testing.T, label string, err error, fault *WinnerFault) {
	t.Helper()
	causeassert.Reject(t, label, err, taskfault.ErrIdentityMismatch)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s over an unproven different winner = %v; want uncertain durability, not an identity mismatch", label, err)
	}
	if fault.acknowledged == 0 {
		t.Fatalf("%s decided without acknowledging the winner", label)
	}
}

func (f *WinnerFault) Acknowledgements() int { return f.acknowledged }

// existingWinnerBarrier fails every directory acknowledgement of one
// destination, so a caller that trusts visibility alone is observable.
type existingWinnerBarrier struct {
	faultfixture.BaseFaultInjector
	target string
}

func (f *existingWinnerBarrier) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == f.target {
		return errors.New("injected existing-winner barrier failure")
	}
	return nil
}

func FailWinner(target string) *existingWinnerBarrier { return &existingWinnerBarrier{target: target} }
