package wirefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

const (
	OwnerWireEmptySource          = `"source":{"root_id":"","kind":"","owner_id":"","record_id":"","binding_sha256":""}`
	OwnerWireEmptyRequestSubjects = `,` + OwnerWireEmptySource + `}`
	OwnerWireEmptyReplySubjects   = `,"context":{"sha256":""},` + OwnerWireEmptySource + `,"disposition":{"kind":"","context":{"sha256":""}}}`
	OwnerWireRoot                 = "0123456789abcdef0123456789abcdef"
	OwnerWireDigest               = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	OwnerWireRequestJSON          = `{"protocol":4,"root_id":"` + OwnerWireRoot + `","owner":{"sequence":1,"epoch":"` + OwnerWireRoot + `","intent_sha256":"` + OwnerWireDigest + `"},"publication_sha256":"` + OwnerWireDigest + `","client":{"pid":7,"start_token":"fixture:7"},"action":"status","target":{"root":"","root_id":""},"context":{"sha256":""},"deadline":"2026-11-03T00:00:30Z"` + OwnerWireEmptyRequestSubjects + "\n"
	OwnerWireReplyJSON            = `{"protocol":4,"root_id":"` + OwnerWireRoot + `","owner_ref":{"sequence":1,"epoch":"` + OwnerWireRoot + `","intent_sha256":"` + OwnerWireDigest + `"},"publication_sha256":"` + OwnerWireDigest + `","action":"status","target":{"root":"","root_id":""},"startup":{"sequence":0,"epoch":"","intent_sha256":""},"code":"ok"` + OwnerWireEmptyReplySubjects + "\n"
)

func OwnerRequestFixture() ownerframe.OwnerRequest {
	return ownerframe.OwnerRequest{Protocol: ownerwire.Protocol, RootID: OwnerWireRoot, Owner: infrastartup.StartupReference{Sequence: 1, Epoch: OwnerWireRoot, IntentSHA256: OwnerWireDigest}, PublicationSHA256: OwnerWireDigest, Client: infrastartup.ProcessIdentity{PID: 7, StartToken: "fixture:7"}, Action: ownerframe.OwnerStatus, Deadline: "2026-11-03T00:00:30Z"}
}

func OwnerReplyFixture() ownerframe.OwnerReply {
	return ownerframe.OwnerReply{Protocol: ownerwire.Protocol, RootID: OwnerWireRoot, OwnerRef: infrastartup.StartupReference{Sequence: 1, Epoch: OwnerWireRoot, IntentSHA256: OwnerWireDigest}, PublicationSHA256: OwnerWireDigest, Action: ownerframe.OwnerStatus, Code: ownerframe.OwnerOK}
}
