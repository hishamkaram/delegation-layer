package collectionfixture_test

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/collectionfixture"
)

func TestHeldCollectionCohortBriefIsExactAndCollectorsAreIndependent(t *testing.T) {
	const size = 70000
	cohort := collectionfixture.NewHeldCollectionCohort(t, size, 2)
	first, second := cohort.OpenCollector(t, 0), cohort.OpenCollector(t, 0)
	if first.TaskDir() == second.TaskDir() {
		t.Fatal("collectors share one TaskDir handle")
	}
	brief, err := first.TaskDir().ReadBrief()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(brief, collectionfixture.FixtureBrief(size)) {
		t.Fatalf("brief is %d bytes and differs from the fixture brief", len(brief))
	}
	other := cohort.OpenCollector(t, 1)
	if other.TaskDir().TaskID == first.TaskDir().TaskID {
		t.Fatal("independent tasks share an identity")
	}
}

func TestHeldCollectionCohortCloseReleasesLeasesAndIsIdempotent(t *testing.T) {
	cohort := collectionfixture.NewHeldCollectionCohort(t, 1024, 2)
	handles := []*collectionfixture.CollectionHandle{cohort.OpenCollector(t, 0), cohort.OpenCollector(t, 1)}
	for _, handle := range handles {
		released, err := handle.TaskDir().RunnerLeaseReleased()
		if err != nil || released {
			t.Fatalf("lease released before Close = %t, %v", released, err)
		}
	}
	if err := cohort.Close(); err != nil {
		t.Fatal(err)
	}
	for _, handle := range handles {
		released, err := handle.TaskDir().RunnerLeaseReleased()
		if err != nil || !released {
			t.Fatalf("lease released after Close = %t, %v", released, err)
		}
	}
	if err := cohort.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	for _, handle := range handles {
		if err := handle.Close(); err != nil {
			t.Fatal(err)
		}
		if err := handle.Close(); err != nil {
			t.Fatalf("second handle Close = %v", err)
		}
	}
}
