package rootidentity

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ValidateHistoricalIntent(intent infrastartup.StartupIntent, pin taskdir.RootPin) error {
	if _, err := intent.Digest(); err != nil {
		return err
	}
	inputs := intent.Inputs
	if inputs.Root != pin.Root() || inputs.RootID != pin.RootID() {
		return fmt.Errorf("%w: startup intent does not match journal root", infraorigin.ErrIdentity)
	}
	return nil
}

// Historical records belong to the namespace even after a reboot changes native
// coordinates. Only a current writer additionally binds the live boot and pin.
func ValidateCurrentIntent(intent infrastartup.StartupIntent, pin taskdir.RootPin, bootID string) error {
	if err := ValidateHistoricalIntent(intent, pin); err != nil {
		return err
	}
	inputs := intent.Inputs
	if bootid.Compare(inputs.BootID, bootID) != bootid.Same || inputs.RootDevice != pin.Device() || inputs.RootInode != pin.Inode() {
		return fmt.Errorf("%w: startup intent does not match current boot and native root", infraorigin.ErrIdentity)
	}
	return nil
}
