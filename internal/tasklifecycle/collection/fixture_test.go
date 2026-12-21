package collection_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/collectionfixture"
)

func TestCollectWatchPreservesCallerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cohort := collectionfixture.NewHeldCollectionCohort(t, 4096, 1)
		handle := cohort.OpenCollector(t, 0)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		canceled := make(chan struct{})
		go func() {
			time.Sleep(10 * time.Millisecond)
			cancel()
			close(canceled)
		}()
		result, err := collection.CollectContext(ctx, cohort.Root(), handle.TaskDir(), collection.CollectionOptions{Watch: time.Second})
		<-canceled
		if !errors.Is(err, context.Canceled) || result.Pending != "" || result.Waiting {
			t.Fatalf("caller cancellation became successful pending observation: %+v, %v", result, err)
		}
	})
}

func TestHeldCollectionCohortCollectsPendingPublication(t *testing.T) {
	for _, shape := range collectionCohortShapes {
		t.Run(shape.name, func(t *testing.T) {
			cohort := collectionfixture.NewHeldCollectionCohort(t, 4096, shape.tasks)
			collectors := make([]*collectionfixture.CollectionHandle, shape.collectors)
			for index := range collectors {
				collectors[index] = cohort.OpenCollector(t, index%shape.tasks)
			}
			if got := len(cohort.TaskIDs()); got != shape.tasks {
				t.Fatalf("task count = %d, want %d", got, shape.tasks)
			}
			completed, err := collectCohortOnce(cohort.Root(), collectors, collection.CollectionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if completed != shape.collectors {
				t.Fatalf("completed = %d, want %d", completed, shape.collectors)
			}
			requireLeasesHeld(t, collectors)
		})
	}
}

func requireLeasesHeld(t *testing.T, collectors []*collectionfixture.CollectionHandle) {
	t.Helper()
	for index, collector := range collectors {
		released, err := collector.TaskDir().RunnerLeaseReleased()
		if err != nil || released {
			t.Fatalf("collector %d runner lease released = %t, %v; want held", index, released, err)
		}
	}
}

func TestHeldCollectionCohortHasNoSupervisorAuthority(t *testing.T) {
	cohort := collectionfixture.NewHeldCollectionCohort(t, 1024, 1)
	handle := cohort.OpenCollector(t, 0)
	if _, err := collectCohortOnce(cohort.Root(), []*collectionfixture.CollectionHandle{handle}, collection.CollectionOptions{Watch: 0}); err != nil {
		t.Fatal(err)
	}
	// Submission is the supervisor admission record; its absence and the
	// absence of the inert supervisor paths show nothing reached a supervisor.
	for _, path := range []string{
		filepath.Join(handle.TaskDir().Dir, "submit.json"),
		filepath.Join(handle.TaskDir().Dir, "supervisor.ref.json"),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s exists or failed: %v", path, err)
		}
	}
	_, meta, err := handle.TaskDir().PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(meta.SupervisorConfig.ConfigPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("supervisor config path exists or failed: %v", err)
	}
}
