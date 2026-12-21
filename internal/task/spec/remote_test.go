package spec

import (
	"strings"
	"testing"

	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
)

func TestRemoteBindingParticipatesInRequestEquality(t *testing.T) {
	a := &TaskRecord{}
	b := &TaskRecord{}
	if !CompareRequests(a, b) {
		t.Fatal("historical absent bindings differ")
	}
	a.Remote = &taskremote.RemoteBinding{OriginRootID: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64), OutputPaths: []string{"result.txt"}}
	if CompareRequests(a, b) {
		t.Fatal("remote binding ignored")
	}
	b.Remote = a.Remote.Clone()
	if !CompareRequests(a, b) {
		t.Fatal("matching bindings differ")
	}
	b.Remote.OutputPaths[0] = "different.txt"
	if CompareRequests(a, b) {
		t.Fatal("output selection not immutable")
	}
	if a.Remote.OutputPaths[0] != "result.txt" {
		t.Fatal("clone shares output storage")
	}
}
