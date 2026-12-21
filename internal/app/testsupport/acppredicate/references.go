package acppredicate

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/catalogref"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// Version is the current ACP output contract version, whose answer
// is the final root message run; its pinned digests are the independent
// expectation for fresh tasks and every new successor.
const Version = "acp-v2"

var digests = map[string]string{
	config.ModeReadOnly:       "baa34ff1bf27c2a15152509de747058d8ac00d48b373729c934c19466d84af57",
	config.ModeWorkspaceWrite: "e06654f08b1808e1cecd621efe0a7dba2e1179895d2253e754e34a14162f9214",
}

// previousVersion is the historical ACP output contract, whose answer is
// all root text of the prompt. Its digests never change: admitted acp-v1
// records keep reconstructing and replaying under them.
const previousVersion = "acp-v1"

var previousDigests = map[string]string{
	config.ModeReadOnly:       "84091a88654cbbef98c32c623559b98a510f5edc7e7efc7df47373a47a8115ca",
	config.ModeWorkspaceWrite: "10d0b4534c133b94adebcb4c4403bd25ae5af9da50732cd28d2f30712d1c1059",
}

// Current is the registered current ACP predicate pinned for mode.
func Current(t *testing.T, mode string) predicateref.PredicateRef {
	t.Helper()
	return catalogref.Require(t, upgradetarget.Registration(t, upgradetarget.OpenCode), mode, Version, digests[mode])
}

// Previous is the registered historical acp-v1 predicate pinned
// for mode.
func Previous(t *testing.T, mode string) predicateref.PredicateRef {
	t.Helper()
	return catalogref.Require(t, upgradetarget.Registration(t, upgradetarget.OpenCode), mode, previousVersion, previousDigests[mode])
}
