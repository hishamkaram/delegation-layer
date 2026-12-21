package queueidentity

import (
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
)

// RemovalArgs accepts each requested ID once and only when a single ended row matches it.
func RemovalArgs(snapshot queuestatus.QueueSnapshot, ids []int64) ([]string, bool) {
	if len(ids) == 0 {
		return nil, false
	}
	ended := make(map[int64]int, len(snapshot.Jobs))
	for _, job := range snapshot.Jobs {
		if job.State == protocol.StateEnded {
			ended[job.ID]++
		}
	}
	args := make([]string, 1, len(ids)+1)
	args[0] = "remove"
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if ended[id] != 1 {
			return nil, false
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, false
		}
		seen[id] = struct{}{}
		args = append(args, strconv.FormatInt(id, 10))
	}
	return args, true
}
