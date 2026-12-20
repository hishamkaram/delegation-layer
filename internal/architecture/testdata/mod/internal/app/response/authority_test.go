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
