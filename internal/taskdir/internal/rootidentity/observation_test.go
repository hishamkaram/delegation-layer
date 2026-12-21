package rootidentity_test

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"golang.org/x/sys/unix"
)

func TestRootPinRejectsUnverifiableNativeInode(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	directory, err := os.Open(store.Root)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, directory.Close()) }()
	var native unix.Stat_t
	testassert.Must(t, unix.Fstat(int(directory.Fd()), &native))
	if rootidentity.Mismatch(&native, &native) {
		t.Fatal("actual private directory identity refused")
	}
	zeroInode := native
	zeroInode.Ino = 0
	if !rootidentity.Mismatch(&zeroInode, &zeroInode) {
		t.Fatal("matching zero inodes were treated as verifiable identity")
	}
	zeroDevice := native
	zeroDevice.Dev = 0
	if rootidentity.Mismatch(&zeroDevice, &zeroDevice) {
		t.Fatal("device zero was rejected despite verifiable inode")
	}
}
