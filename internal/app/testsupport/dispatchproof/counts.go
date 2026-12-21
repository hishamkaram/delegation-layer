package dispatchproof

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Counts struct {
	nodes  map[error]int
	owners map[*taskdir.Store]int
}

func Count(cause error, stores []*taskdir.Store) Counts {
	// These fixture errors have comparable identities. Count exact nodes once
	// through the canonical walker, rather than counting ancestor As matches.
	nodeCounts := make(map[error]int)
	prooferr.AnyErrorNode(cause, func(node error) bool {
		nodeCounts[node]++
		return false
	})
	owners := make(map[*taskdir.Store]int)
	seen := make(map[*dispatchcustody.Error]bool)
	for node := range nodeCounts {
		var retained *dispatchcustody.Error
		if errors.As(node, &retained) && !seen[retained] {
			for _, store := range stores {
				if retained.Holds(store) {
					owners[store] += nodeCounts[retained]
					break
				}
			}
			seen[retained] = true
		}
	}
	return Counts{nodes: nodeCounts, owners: owners}
}

func (counts Counts) RequireStore(t *testing.T, store *taskdir.Store) {
	t.Helper()
	if counts.owners[store] != 1 {
		t.Fatalf("projection retained Store %p %d times", store, counts.owners[store])
	}
}

func (counts Counts) RequireCauses(t *testing.T, causes []error) {
	t.Helper()
	for _, cause := range causes {
		if count := counts.nodes[cause]; count != 1 {
			t.Fatalf("projection retained cause %v %d times", cause, count)
		}
	}
}
