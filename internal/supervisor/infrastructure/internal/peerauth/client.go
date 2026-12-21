package peerauth

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func Client(client infrastartup.ProcessIdentity) error {
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return err
	}
	if client != (infrastartup.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()}) {
		return infraorigin.ErrIdentity
	}
	return nil
}
