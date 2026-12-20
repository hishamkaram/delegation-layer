package endpointpeer

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestVerifyPrivateExecutionPeer(t *testing.T) {
	identity := processid.Identity{PID: 41, StartToken: "linux:7"}
	uid := 501
	tests := []struct {
		name   string
		before processid.Identity
		after  processid.Identity
		peer   Peer
		detail string
	}{
		{name: "verified", before: identity, after: identity, peer: Peer{PID: 41, UID: uid}},
		{name: "absent before", before: processid.Identity{PID: 41}, after: identity, peer: Peer{PID: 41, UID: uid}, detail: "absent"},
		{name: "absent after", before: identity, after: processid.Identity{PID: 41}, peer: Peer{PID: 41, UID: uid}, detail: "absent"},
		{name: "restarted", before: identity, after: processid.Identity{PID: 41, StartToken: "linux:8"}, peer: Peer{PID: 41, UID: uid}, detail: "changed"},
		{name: "wrong peer", before: identity, after: identity, peer: Peer{PID: 42, UID: uid}, detail: "not the recorded process"},
		{name: "wrong user", before: identity, after: identity, peer: Peer{PID: 41, UID: uid + 1}, detail: "another user"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := Verify(test.before, test.after, test.peer, uid)
			if test.detail == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, protocol.ErrBinding) || !strings.Contains(err.Error(), test.detail) {
				t.Fatalf("verify error = %v, want ErrBinding with %q", err, test.detail)
			}
		})
	}
}
