package origininventory

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/namespacerefusal"
)

// RefusalEntry projects only an already verified canonical refusal.
func RefusalEntry(gateway, id string, refusal *namespacerefusal.NamespaceRefusal) *Entry {
	if refusal.Origin != nil && refusal.Origin.GatewayID != gateway {
		return nil
	}
	return &Entry{TaskID: id, Resolution: "permanently_refused", Origin: refusal.Origin}
}
