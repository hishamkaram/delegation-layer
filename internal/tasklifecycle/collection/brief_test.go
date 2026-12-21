package collection_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/briefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/collectionfixture"
)

const collectionBriefFixtureSize = 4096

// briefMutations alter the brief file of a held-pending task. Each keeps the
// file a private regular file, so only its content identity differs.
var briefMutations = []struct {
	name   string
	mutate func(brief []byte) []byte
}{
	{"truncated", func(brief []byte) []byte { return brief[:len(brief)-1] }},
	{"emptied", func(brief []byte) []byte { return nil }},
	{"grown", func(brief []byte) []byte { return append(bytes.Clone(brief), 'x') }},
	{"same-length", func(brief []byte) []byte {
		changed := bytes.Clone(brief)
		changed[len(changed)/2] ^= 0xff
		return changed
	}},
}

// requireConcreteBriefFault asserts that a collection ended on the concrete
// brief identity fault and not on a stale or cached pending publication.
func requireConcreteBriefFault(t *testing.T, result collection.CollectionResult, err error) {
	t.Helper()
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("collect error = %v, want %v", err, taskfault.ErrIdentityMismatch)
	}
	if collectionwait.PendingOnly(err) {
		t.Fatalf("brief fault classified as pending: %v", err)
	}
	if result.Pending != "" || result.Waiting || result.Completion != nil {
		t.Fatalf("collect reported pending=%q waiting=%t completion=%v beside the brief fault", result.Pending, result.Waiting, result.Completion)
	}
}

// TestCollectObservesBriefChangeOnTheSameHandleBetweenCalls proves that a
// handle that already collected a valid pending task re-validates the brief
// on every call. A cached valid result or stale pending state would return
// the pending publication after the brief changed or ignore its restoration.
func TestCollectObservesBriefChangeOnTheSameHandleBetweenCalls(t *testing.T) {
	for _, mutation := range briefMutations {
		t.Run(mutation.name, func(t *testing.T) {
			cohort := collectionfixture.NewHeldCollectionCohort(t, collectionBriefFixtureSize, 1)
			handle := cohort.OpenCollector(t, 0)
			td := handle.TaskDir()
			briefPath := filepath.Join(td.Dir, "brief.md")
			original := collectionfixture.FixtureBrief(collectionBriefFixtureSize)

			result, err := collection.Collect(cohort.Root(), td, collection.CollectionOptions{})
			if pendingErr := pendingPublicationError(result, err); pendingErr != nil {
				t.Fatalf("collect of the intact brief: %v", pendingErr)
			}
			briefixture.Write(t, briefPath, mutation.mutate(original))
			result, err = collection.Collect(cohort.Root(), td, collection.CollectionOptions{})
			requireConcreteBriefFault(t, result, err)

			briefixture.Write(t, briefPath, original)
			result, err = collection.Collect(cohort.Root(), td, collection.CollectionOptions{})
			if pendingErr := pendingPublicationError(result, err); pendingErr != nil {
				t.Fatalf("collect after the brief was restored: %v", pendingErr)
			}
		})
	}
}

// TestCollectWatchObservesBriefChangeBetweenPasses changes the brief while a
// watch is already past its first pass. The watch must end on the concrete
// fault, before its bound, instead of reporting a stale pending publication.
func TestCollectWatchObservesBriefChangeBetweenPasses(t *testing.T) {
	for _, mutation := range briefMutations {
		t.Run(mutation.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cohort := collectionfixture.NewHeldCollectionCohort(t, collectionBriefFixtureSize, 1)
				handle := cohort.OpenCollector(t, 0)
				td := handle.TaskDir()
				briefPath := filepath.Join(td.Dir, "brief.md")
				const watch = 300 * time.Millisecond
				const changeAfter = 100 * time.Millisecond

				changed := make(chan error, 1)
				go func() {
					time.Sleep(changeAfter)
					changed <- os.WriteFile(briefPath, mutation.mutate(collectionfixture.FixtureBrief(collectionBriefFixtureSize)), 0o600)
				}()
				start := time.Now()
				result, err := collection.Collect(cohort.Root(), td, collection.CollectionOptions{Watch: watch})
				elapsed := time.Since(start)
				if writeErr := <-changed; writeErr != nil {
					t.Fatal(writeErr)
				}
				requireConcreteBriefFault(t, result, err)
				if elapsed < changeAfter || elapsed >= watch {
					t.Fatalf("watch ended after %s, want a fault after the change at %s and before %s", elapsed, changeAfter, watch)
				}
			})
		})
	}
}
