package remoteintent

import (
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func Request(operation remoteprotocol.Operation, root string, intent *remoteprotocol.Intent, digest string, brief []byte) remoteprotocol.Request {
	return remoteprotocol.Request{Version: 1, Operation: operation, Root: root, Expected: &intent.Destination, TaskID: intent.TaskID, Intent: intent, IntentSHA256: digest, Data: brief}
}
