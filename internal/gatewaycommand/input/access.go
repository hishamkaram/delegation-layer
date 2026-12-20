package input

import (
	"errors"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
)

func validateAccessMode(mode string) error {
	return deviceclient.AccessMode(mode).Validate()
}

func (a *Arguments) validateAccess(positional []string) error {
	switch a.AccessAction {
	case "show", "migrate":
		if len(positional) != 0 {
			return errors.New("gateway access show/migrate accepts no operands")
		}
	case "set":
		if len(positional) != 1 {
			return errors.New("gateway access set requires unrestricted or workspaces")
		}
		a.AccessMode = positional[0]
		return validateAccessMode(a.AccessMode)
	default:
		return errors.New("gateway access requires show, set or migrate")
	}
	return nil
}
