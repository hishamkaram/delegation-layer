package launchset

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
)

func AppendUnique(refs []launchidentity.LaunchRef, ref launchidentity.LaunchRef) []launchidentity.LaunchRef {
	for _, existing := range refs {
		if existing.PID() == ref.PID() && existing.PGID() == ref.PGID() && incarnation.Matches(existing.StartToken(), ref.StartToken()) {
			return refs
		}
	}
	return append(refs, ref)
}

func containsLaunchRefIdentity(refs []launchidentity.LaunchRef, candidate launchidentity.LaunchRef) bool {
	for _, ref := range refs {
		if ref.PID() == candidate.PID() && incarnation.Matches(ref.StartToken(), candidate.StartToken()) {
			return true
		}
	}
	return false
}
