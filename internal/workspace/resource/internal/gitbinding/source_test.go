package gitbinding_test

import (
	"errors"
	"testing"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestSourceCommonDirIdentityIsOptionalAndComplete(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	source.CommonDirDevice = 7
	if err := resource.RecordSource(t.Context(), source); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("partial common-directory identity error=%v", err)
	}
	pinned := gitfixture.Source(t).WithCommonDirIdentity(locationcontract.DirectoryIdentity{Device: 7, Inode: 11})
	if err := resource.RecordSource(t.Context(), pinned); err != nil {
		t.Fatal(err)
	}
	stored, err := resource.Source(t.Context())
	identity, recorded := stored.CommonDirIdentity()
	if err != nil || !recorded || identity != (locationcontract.DirectoryIdentity{Device: 7, Inode: 11}) {
		t.Fatalf("stored source=%+v, %v", stored, err)
	}
	if _, recorded = gitfixture.Source(t).CommonDirIdentity(); recorded {
		t.Fatal("legacy source reported a recorded common-directory identity")
	}
}
