package collect

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// A download directory recorded for another destination refuses this one
// only once the owner record is proven.
func TestDownloadOwnerMismatchIsReportedOnlyOnceProven(t *testing.T) {
	fixture := newDownloadProofFixture(t)
	if err := fixture.open(t); err != nil {
		t.Fatal(err)
	}
	other := fixture
	other.intent.Destination.RootID = strings.Repeat("d", 32)
	prooffixture.AssertReferenceVerdict(t, fixture.store, fixture.intent.TaskID, taskfault.ErrIdentityMismatch, func() error {
		return other.open(t)
	})
}
