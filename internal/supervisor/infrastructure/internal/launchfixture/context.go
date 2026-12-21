package launchfixture

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

func LaunchContextFixture(t *testing.T) infralaunch.LaunchContext {
	t.Helper()
	origin := originfixture.TestOrigin(t)
	return infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: origin.Root(), RootID: origin.RootID(), OS: "linux",
		ControlEnvironment:     []string{"HOME=/selected", "CALLBACK_CONTEXT=preserved"},
		MaintenanceEnvironment: []string{}, SupervisorExecutable: filepath.Join(origin.Root(), "pueue"),
	}
}
