package endpointpeer

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// Peer is the credential the kernel reports for the process
// that accepted a connection on the private endpoint.
type Peer struct {
	PID int
	UID int
}

// verifyPrivateExecutionPeer binds the endpoint peer to one process
// incarnation: the recorded PID kept the same nonempty start token on both
// sides of the connection, and the kernel reported that PID and the caller's
// effective UID for the accepting process.
func Verify(before, after processid.Identity, peer Peer, uid int) error {
	if before.StartToken == "" || after.StartToken == "" {
		return fmt.Errorf("%w: recorded private supervisor process is absent", protocol.ErrBinding)
	}
	if before.PID != after.PID || before.StartToken != after.StartToken {
		return fmt.Errorf("%w: private supervisor process identity changed during observation", protocol.ErrBinding)
	}
	if peer.PID != before.PID {
		return fmt.Errorf("%w: private supervisor endpoint peer is not the recorded process", protocol.ErrBinding)
	}
	if peer.UID != uid {
		return fmt.Errorf("%w: private supervisor endpoint peer belongs to another user", protocol.ErrBinding)
	}
	return nil
}
