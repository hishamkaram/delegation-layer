package remotetest

import (
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func ResponseFor(r protocol.Request) protocol.Response {
	digest := ""
	if r.Intent != nil {
		var err error
		digest, err = intentrecord.Digest(*r.Intent)
		if err != nil {
			panic(err)
		}
	}
	return protocol.Response{Version: 1, Identity: BriefIntent().Destination, Envelope: []byte(`{"admission":"admitted","liveness":"running","publication":"unknown"}`), Existing: true, RequestSHA256: digest}
}
