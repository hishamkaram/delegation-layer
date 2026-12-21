package taskdir

import "example.test/fixture/internal/taskdir/filelease"

type (
	PathProjectCustody    struct{}
	RemoteByteLease       struct{}
	ConnectorContextLease struct{}
	ConnectorControlGuard struct{}
	ControlLifetime       struct{ control *ControlDir }
	LifetimeOwnerLease    struct{ owner *filelease.LockFile }
	RemoteDataUse         struct{ lease *RemoteByteLease }
	RemoteUseCleanupError struct{ use *RemoteDataUse }
	StopPermit            struct{ state *stopState }
	stopState             struct{ maintenance *filelease.LockFile }
	RootPin               struct{ inode uint64 }
)
