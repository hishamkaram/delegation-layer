// Package remotetest provides remote request fixtures shared by wire and journal tests.
package remotetest

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func BriefIntent() protocol.Intent {
	return protocol.Intent{Version: 1, OriginRootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), Device: "worker", Executable: "delegate", Destination: protocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:known", Root: "/var/state/delegate", RootID: strings.Repeat("c", 32)}, Provider: "claude:print", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, RemoteCwd: "/work", Brief: protocol.Descriptor{Name: "brief", Length: 5, SHA256: taskdigest.ComputeSHA256([]byte("hello"))}}
}
