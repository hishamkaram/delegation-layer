package projectionfixture

import (
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clrevisionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/revisionfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// The projection revisions are the follow-up revisions sealed by completed
// tasks before the failed-request and quota clauses existed: read-only
// native-permissions-v6 and workspace-write native-permissions-v7. They share
// version strings with the current revisions and differ by digest. The
// digests are the ones recorded in those tasks' immutable metadata.
const (
	projectionReadDigest  = "d750a584e223e4c80f2cc165c6ee4cc6d7b664b26a740119671990c966cc36cb"
	projectionWriteDigest = "35853e32272b55b35b2276309ae7f57909d2d462ebed65b88e30f26f62616f11"
)

// Revision pairs each recorded projection reference with the
// current digest of the same version and the native permission its task
// recorded.
type Revision struct {
	Mode, Version, Digest, Current, Approval string
}

func All() []Revision {
	return []Revision{
		{clcontract.Mode, "native-permissions-v6", projectionReadDigest, clrevisionfixture.FollowUpReadDigest, "plan"},
		{clcontract.WorkspaceWriteMode, "native-permissions-v7", projectionWriteDigest, clrevisionfixture.FollowUpWriteDigest, "bypassPermissions"},
	}
}

func Reference(mode, version, digest string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: clcontract.Provider, Mode: mode, Version: version, SHA256: digest}
}
