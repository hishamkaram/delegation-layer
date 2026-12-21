package placementobs

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
)

// Observation captures a single native placement and identity sample.
type Observation struct {
	PID             int    `json:"pid"`
	Present         bool   `json:"present"`
	StartToken      string `json:"process_start"`
	ParentPID       int    `json:"ppid"`
	GroupID         int    `json:"pgid"`
	SessionID       int    `json:"session_id"`
	Cgroup          string `json:"cgroup"`
	ScopeMarked     bool   `json:"scope_marked"`
	OrphanedFrom    int    `json:"orphaned_from,omitempty"`
	ScopePresent    bool   `json:"persistent_scope_present"`
	IdentityMatches bool   `json:"identity_matches"`
}

// Empty inputs are not an identity observation. Platform equivalence stays
// with the production owner, including Darwin exec and legacy compatibility.
func TokensMatch(observed, persisted string) bool {
	return observed != "" && persisted != "" && incarnation.Matches(observed, persisted)
}

type Observe func(context.Context, int, string) (Observation, error)
