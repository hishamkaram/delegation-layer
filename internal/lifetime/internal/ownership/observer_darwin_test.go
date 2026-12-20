//go:build darwin

package ownership

import (
	"testing"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
)

func TestDarwinDiscoveryDoesNotClaimUnrelatedObserverChild(t *testing.T) {
	root, err := launchidentity.NewLaunchRef(100, "darwin-v2:10:20:100", 100)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := processidentity.NewProcessRef(10, "darwin-v2:1:2:10")
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []Snapshot{
		{PID: 10, ParentPID: 1, PGID: 10, SessionID: 10, StartToken: owner.StartToken()},
		{PID: 100, ParentPID: 10, PGID: 100, SessionID: 100, StartToken: root.StartToken(), ScopeMarked: true},
		{PID: 101, ParentPID: 100, PGID: 101, SessionID: 101, StartToken: "darwin-v2:10:21:101", ScopeMarked: true},
		{PID: 200, ParentPID: 10, PGID: 10, SessionID: 10, StartToken: "darwin-v2:10:22:200"},
	}

	refs, err := DiscoverDarwin([]launchidentity.LaunchRef{root}, nil, &owner, nil, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || !containsLaunchRefPID(refs, 100) || !containsLaunchRefPID(refs, 101) {
		t.Fatalf("Darwin owned refs = %#v, want root and nested child", refs)
	}
	if containsLaunchRefPID(refs, 200) {
		t.Fatalf("Darwin discovery claimed unrelated observer child: %#v", refs)
	}
}
