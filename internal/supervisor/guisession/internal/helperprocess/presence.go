package helperprocess

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
)

func Exited(dir *os.Root) (bool, error) {
	recorded, claimed, err := relay.ReadClaim(dir)
	if err != nil || !claimed {
		return false, err
	}
	present, err := Present(recorded)
	return !present, err
}

func Present(recorded relay.Claim) (bool, error) {
	bootID, err := bootid.Current()
	if err != nil {
		return true, err
	}
	if bootid.Compare(recorded.BootID, bootID) == bootid.Different {
		return false, nil
	}
	ref, err := processidentity.NewProcessRef(recorded.PID, recorded.StartToken)
	if err != nil {
		return true, err
	}
	return processwatch.ProcessPresent(ref)
}
