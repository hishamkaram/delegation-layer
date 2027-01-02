package exchange_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
)

// A caller must read another owner's answer as it reads its own wait.
func TestReplyCauseSeparatesAStartInProgressFromABusyOwner(t *testing.T) {
	if err := exchange.ReplyCause(ownerframe.OwnerStarting); !startcontention.Only(err) || errors.Is(err, infraprotocol.ErrOwnerBusy) {
		t.Fatalf("starting reply cause: %v", err)
	}
	if err := exchange.ReplyCause(ownerframe.OwnerBusy); startcontention.Only(err) || !errors.Is(err, infraprotocol.ErrOwnerBusy) {
		t.Fatalf("busy reply cause: %v", err)
	}
}
