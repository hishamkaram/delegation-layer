package guardedtask

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

// The negotiated task family exposes fixed typed failures even when origin
// loading or root selection fails before an inner read/mutation is entered.
func Typed(a commandinput.Values, cause error) bool {
	if a.Connector.ExpectedRoot == "" || cause == nil {
		return false
	}
	switch a.Command {
	case "events", "logs", "reply", "steer":
		return true
	case "status":
		return a.Connector.ObserveOnly
	default:
		return false
	}
}
