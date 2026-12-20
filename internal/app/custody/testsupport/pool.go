package testsupport

import (
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// NewTaskInPool records a lifetime of a new private task with the given
// placement, closed by cause unless cause is LifetimeOpen, and binds one
// view for its owner. Tasks sharing a placement share one real pool, so their
// releases share its images.
func NewTaskInPool(t *testing.T, store *taskdir.Store, id string, placement *lifetimeplacement.LifetimeCustodyPlacement, cause string) *lifetimerecord.LifetimeRegistrationRecord {
	t.Helper()
	td := placedTask(t, store, id, supervisorroot.ConfigPath(store.Root))
	registration := RecordLifetime(t, td, placement, cause)
	BindView(t, registration)
	return registration
}

// OpenDescriptorCount counts this process's open file descriptors through the
// descriptor directory both Linux and macOS provide. The listing's own
// descriptor is counted the same way on every call.
func OpenDescriptorCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TaskID(digit string) string { return strings.Repeat(digit, 32) }
