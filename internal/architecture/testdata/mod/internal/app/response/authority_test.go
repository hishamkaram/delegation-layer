package response

import (
	td "example.test/fixture/internal/taskdir"
	"example.test/fixture/internal/taskdir/filelease"
)

var forged *td.SubmissionPermit // want "ownership/capability storage capability SubmissionPermit"

var acquired *filelease.LockFile // want "ownership/capability storage capability LockFile"

var borrowedPathProjectCustody *td.PathProjectCustody // want "ownership/capability storage capability PathProjectCustody"

var borrowedRemoteByteLease *td.RemoteByteLease // want "ownership/capability storage capability RemoteByteLease"

var borrowedConnectorContextLease *td.ConnectorContextLease // want "ownership/capability storage capability ConnectorContextLease"

var borrowedConnectorControlGuard *td.ConnectorControlGuard // want "ownership/capability storage capability ConnectorControlGuard"

// A pin is a value observation. A descriptor under construction can be closed.
var observed td.RootPin

type BorrowedOpening struct {
	*filelease.Opening // want "ownership/capability storage capability Opening"
}

func abandon(value BorrowedOpening) error {
	return value.Discard() // want "ownership/capability storage capability Opening"
}

var (
	lifetime *td.ControlLifetime       // want "ownership/capability storage capability ControlLifetime"
	owner    *td.LifetimeOwnerLease    // want "ownership/capability storage capability LifetimeOwnerLease"
	stop     *td.StopPermit            // want "ownership/capability storage capability StopPermit"
	remote   *td.RemoteDataUse         // want "ownership/capability storage capability RemoteDataUse"
	retry    *td.RemoteUseCleanupError // want "ownership/capability storage capability RemoteUseCleanupError"
)
