package scheduleproof

import (
	"os"
	"testing"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func CollectionFault(t *testing.T, td *taskdir.TaskDir, phase string, observation scheduleoccurrence.Observation, release *scheduleoccurrence.Release) {
	t.Helper()
	if phase == "unreadable" {
		if release != nil || !observation.ObservedAt.IsZero() {
			t.Fatalf("failed post-read published partial facts: observation=%+v release=%+v", observation, release)
		}
		return
	}
	if release == nil || release.Kind != scheduleoccurrence.ReleaseClosed || observation.FaultCode != "collection_failed" {
		t.Fatalf("collection diagnostic erased valid closure/observation: observation=%+v release=%+v", observation, release)
	}
	want := task.PublicationPending
	if phase == "matching" {
		want = task.PublicationCommitted
		ref, refErr := td.OutcomeReference()
		if refErr != nil || ref != observation.OutcomeSHA256 {
			t.Fatalf("durable winner not retained: %q %+v %v", ref, observation, refErr)
		}
	}
	if observation.Publication != want {
		t.Fatalf("publication=%v want %v", observation.Publication, want)
	}
}

func ClosurePublication(t *testing.T, evidence string, observation scheduleoccurrence.Observation, release *scheduleoccurrence.Release, err error) {
	t.Helper()
	switch evidence {
	case "invalid closure":
		if err == nil || release != nil || !observation.ObservedAt.IsZero() {
			t.Fatalf("invalid closure released or collected: observation=%+v release=%+v %v", observation, release, err)
		}
	case "open lifetime":
		if err != nil || release != nil || observation.Publication != task.PublicationPending {
			t.Fatalf("open lifetime was treated as closed: observation=%+v release=%+v %v", observation, release, err)
		}
	case "closed interruption":
		if err != nil || release == nil || observation.Publication != task.PublicationUnknown {
			t.Fatalf("interruption fabricated publication: observation=%+v release=%+v %v", observation, release, err)
		}
	}
}

func RequireUnproven(t *testing.T, observation scheduleoccurrence.Observation, release *scheduleoccurrence.Release, err error) {
	t.Helper()
	causeassert.Require(t, "unproven collection", err, prooferr.ErrUncertainDurability)
	causeassert.Reject(t, "unproven collection", err, task.ErrEvidenceFault, task.ErrInvariantFault, os.ErrNotExist)
	if release != nil || !observation.ObservedAt.IsZero() {
		t.Fatalf("unproven collection = %+v, release=%+v, %v", observation, release, err)
	}
}
