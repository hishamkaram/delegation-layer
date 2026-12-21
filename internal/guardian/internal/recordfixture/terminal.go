package recordfixture

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
)

// openTerminationRecords returns a registration and its empty-scope
// termination: valid evidence that the canonical resolver accepts as an open
// closure, because the earlier owner never recorded the worker's Wait.
func Open(t *testing.T, ownerKind string) (*lifetimerecord.LifetimeRegistrationRecord, *lifetimerecord.LifetimeTerminationRecord) {
	t.Helper()
	created := time.Now().UTC().Truncate(time.Second)
	registration := &lifetimerecord.LifetimeRegistrationRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        RootID,
		TaskID:        TaskID,
		OwnerKind:     ownerKind,
		OwnerSHA256:   strings.Repeat("a", 64),
		ScopeKind:     string(lifetimebackend.KindProcessGroup),
		Assurance:     string(lifetimebackend.AssuranceCooperative),
		ScopeID:       "pg:00000000000000000000000000000000",
		BootID:        "test-boot",
		Deadline:      created.Add(time.Hour).Format(time.RFC3339Nano),
		CreatedAt:     created.Format(time.RFC3339Nano),
	}
	if err := lifetimerecord.ValidateLifetimeRegistrationRecord(registration); err != nil {
		t.Fatalf("registration fixture: %v", err)
	}
	data, err := controlrecord.MarshalCanonical(registration)
	if err != nil {
		t.Fatal(err)
	}
	launchSet, err := launchset.LifetimeLaunchSetDigest(nil)
	if err != nil {
		t.Fatal(err)
	}
	termination := &lifetimerecord.LifetimeTerminationRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             RootID,
		TaskID:             TaskID,
		RegistrationSHA256: taskdigest.ComputeSHA256(data),
		LaunchSetSHA256:    launchSet,
		Cause:              lifetimerecord.LifetimeTerminationCompleted,
		ScopeEmpty:         true,
		ObservedAt:         created.Format(time.RFC3339Nano),
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(lifetimeclosure.LifetimeEvidence{Registration: registration, Termination: termination})
	if err != nil || closure.Closed() {
		t.Fatalf("termination fixture = %+v, %v; want a resolvable open closure", closure, err)
	}
	return registration, termination
}

// closedLifetimeRecords completes openTerminationRecords with the Wait of a
// worker that never started, the evidence a finished owned recovery leaves:
// the canonical resolver accepts it as a closed closure.
func Closed(t *testing.T, ownerKind string) (*lifetimerecord.LifetimeRegistrationRecord, *lifetimerecord.LifetimeTerminationRecord, *lifetimerecord.LifetimeWorkerWaitRecord) {
	t.Helper()
	registration, termination := Open(t, ownerKind)
	wait := &lifetimerecord.LifetimeWorkerWaitRecord{
		SchemaVersion:      task.SchemaVersion,
		RootID:             RootID,
		TaskID:             TaskID,
		RegistrationSHA256: termination.RegistrationSHA256,
		Result:             lifetimerecord.LifetimeWorkerWaitNotStarted,
		ObservedAt:         termination.ObservedAt,
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(lifetimeclosure.LifetimeEvidence{Registration: registration, Termination: termination, WorkerWait: wait})
	if err != nil || !closure.Closed() {
		t.Fatalf("closed lifetime fixture = %+v, %v; want a closed closure", closure, err)
	}
	return registration, termination, wait
}
