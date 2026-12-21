package componentfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// Journal setup can borrow only this root's publication guard. It cannot Start
// a daemon or claim Wait ownership; actual Starts use the component's setup.
func PublicationOptions(t *testing.T, root string, owner *Owner, options pueue.Options) pueue.Options {
	t.Helper()
	if owner == nil || root != owner.Root() {
		t.Fatal("publication setup requires the exact component root owner")
	}
	options.DaemonStartGuard = nil
	options.DaemonWaitOwner = nil
	options.PrivateGenerationGuard = owner
	options.WaitForPendingClose = true
	return options
}
