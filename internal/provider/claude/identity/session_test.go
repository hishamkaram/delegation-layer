package identity

import (
	"testing"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
)

func TestFreshSessionIDIsDeterministicUUIDv5(t *testing.T) {
	got, err := FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	const want = "99b93a5f-a02f-5975-8eea-ea1dd72facb2"
	if got != want || !clcontract.ValidSessionID(got) {
		t.Fatalf("fresh session=%q want=%q", got, want)
	}
	if gotAgain, err := FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID); err != nil || gotAgain != got {
		t.Fatalf("fresh session is not repeatable: %q %v", gotAgain, err)
	}
	if gotOther, err := FreshSessionID(clsessionfixture.RootID, "abcdef0123456789abcdef0123456789"); err != nil || gotOther == got {
		t.Fatalf("task name did not bind UUID: %q %v", gotOther, err)
	}
}
