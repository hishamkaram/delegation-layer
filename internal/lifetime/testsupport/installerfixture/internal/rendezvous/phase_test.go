package rendezvous_test

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/installerfixture/internal/rendezvous"
)

// echo is a shim at the response boundary. It can only see a challenge
// through the same write that would release the shim to answer it.
type echo struct {
	reply          bytes.Buffer
	phase          string
	wrongChallenge bool
}

func (e *echo) Write(nonce []byte) (int, error) {
	body := bytes.Clone(nonce)
	if e.wrongChallenge {
		body[0] ^= 1
	}
	e.reply.Write(body)
	e.reply.WriteString(e.phase)
	return len(nonce), nil
}

func TestRefusesStaleOrOutOfPhaseReplies(t *testing.T) {
	for _, test := range []struct {
		name  string
		phase string
		stale bool
	}{
		{"wrong challenge", "install ", true},
		{"premature cleanup", "cleanup ", false},
		{"truncated", "install", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			shim := &echo{phase: test.phase, wrongChallenge: test.stale}
			if err := rendezvous.Confirm(&shim.reply, shim, "install"); err == nil {
				t.Fatal("authorized interruption without the expected phase and challenge")
			}
		})
	}
}

func TestRejectsUnsolicitedRequests(t *testing.T) {
	shim := &echo{phase: "install "}
	shim.reply.WriteString("unexpected")
	if err := rendezvous.Confirm(&shim.reply, shim, "install"); err == nil {
		t.Fatal("authorized unsolicited reply before stage confirmation")
	}
	if err := rendezvous.Finished(bytes.NewBufferString("extra")); err == nil {
		t.Fatal("ignored another request after the last authorized interruption")
	}
}
