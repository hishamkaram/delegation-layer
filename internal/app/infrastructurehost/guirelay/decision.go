package guirelay

import (
	"errors"
	"log"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
)

// Outcome decides whether the caller may still establish locally.
// Only ErrUnavailable proves that no helper ran owner work; any other relay
// failure ends the birth so that a second owner path never starts.
func Outcome(established infrapreparation.EstablishedOwner, err error) (_ infrapreparation.EstablishedOwner, relayed bool, _ error) {
	if errors.Is(err, guisession.ErrUnavailable) {
		log.Printf("delegate: runtime starts outside the macOS GUI login session; Keychain-backed providers may fail to authenticate: %v", err)
		return infrapreparation.EstablishedOwner{}, false, nil
	}
	return established, true, err
}
