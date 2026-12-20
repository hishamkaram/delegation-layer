package preflight

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
)

// Facts are the helper's own observations, checked against the request.
type Facts struct {
	StateRoot string
	UID       int
	BootID    string
	Now       time.Time
	Session   macsession.Status
}

// Refusal returns the failure code that stops a helper before any owner
// work, or "" when the request may be established in this session.
func Refusal(record relay.Request, facts Facts) string {
	switch {
	case record.Root != facts.StateRoot || record.UID != facts.UID:
		return relay.FailureInvalidRequest
	case bootid.Compare(record.BootID, facts.BootID) != bootid.Same:
		return relay.FailureBootChanged
	case !facts.Now.Before(record.Deadline()):
		return relay.FailureExpired
	case facts.Session != macsession.StatusGUI:
		return relay.FailureNotGUISession
	}
	return ""
}
