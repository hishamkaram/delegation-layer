package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestControlLifetimeRecordsPreserveCanonicalBindings(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	operationID := strings.Repeat("e", 32)
	control, err := store.OpenInspection(operationID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })

	deadline := time.Now().UTC().Add(time.Hour)
	ownerSHA256 := taskdigest.ComputeSHA256([]byte("control-lifetime-owner"))
	lifetime, err := NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerInspection, ownerSHA256, deadline)
	testassert.Must(t, err)
	requireControlLifetimeOwnerValidation(t, control, store.RootID, operationID, ownerSHA256, deadline)

	intentFacts := lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "control-scope-plan-v1",
		BootID:    "control-boot-v1",
		Deadline:  deadline,
	}
	intent, err := lifetime.RecordLifetimeIntentContext(t.Context(), intentFacts)
	testassert.Must(t, err)
	registration, err := lifetime.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "control-process-group",
		BootID:    intentFacts.BootID,
		Deadline:  deadline,
	})
	testassert.Must(t, err)
	requireControlLifetimeRegistrationBinding(t, registration, store.RootID, operationID, ownerSHA256, deadline)
	_, err = lifetime.ReadLifetimeIntentContext(t.Context())
	testassert.Must(t, err)

	worker, err := lifetime.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{
		PID:          2101,
		ProcessStart: "control-worker-start",
		BootID:       intentFacts.BootID,
	})
	testassert.Must(t, err)
	workerDigest := digestControlLifetimeRecord(t, worker)
	_, err = lifetime.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest,
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     controlLifetimeIntPointer(0),
	})
	testassert.Must(t, err)

	launch, err := lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{
		Sequence:     1,
		PID:          2102,
		ProcessStart: "control-launch-start",
		PGID:         2102,
	})
	testassert.Must(t, err)
	requireControlLifetimeLaunchBinding(t, launch, store.RootID, operationID)
	registrationDigest, err := lifetime.LifetimeRegistrationDigestContext(t.Context())
	testassert.Must(t, err)
	requireControlLifetimeRegistrationDigest(t, registrationDigest, registration)

	termination, err := lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	requireControlLifetimeTermination(t, termination)
	has, err := lifetime.HasTerminatedLifetimeContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	requireControlLifetimeTerminationPresent(t, has)
	_, err = lifetime.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 2, PID: 2103, ProcessStart: "after-termination", PGID: 2103})
	if !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("launch after termination error = %v, want terminal task", err)
	}
	requireControlLifetimeRecordNames(t, control)
	if intent.TaskID != operationID {
		t.Fatalf("intent operation binding = %q, want %q", intent.TaskID, operationID)
	}
}

func requireControlLifetimeOwnerValidation(t *testing.T, control *ControlDir, rootID, operationID, ownerSHA256 string, deadline time.Time) {
	t.Helper()
	_, err := NewControlLifetime(control, rootID, operationID, "unknown-owner", ownerSHA256, deadline)
	if !errors.Is(err, taskfault.ErrInvalidEnum) {
		t.Fatalf("invalid owner error = %v, want invalid enum", err)
	}
	if _, err = NewControlLifetime(control, rootID, operationID, lifetimerecord.LifetimeOwnerWorkspace, ownerSHA256, deadline); err != nil {
		t.Fatalf("workspace owner error = %v, want accepted owner kind", err)
	}
}

func requireControlLifetimeRegistrationBinding(t *testing.T, record *lifetimerecord.LifetimeRegistrationRecord, rootID, operationID, ownerSHA256 string, deadline time.Time) {
	t.Helper()
	if record.RootID != rootID || record.TaskID != operationID || record.OwnerKind != lifetimerecord.LifetimeOwnerInspection || record.OwnerSHA256 != ownerSHA256 || record.Deadline != deadline.Format(time.RFC3339Nano) {
		t.Fatalf("registration binding = %+v", record)
	}
}

func requireControlLifetimeLaunchBinding(t *testing.T, record *lifetimerecord.LifetimeLaunchRecord, rootID, operationID string) {
	t.Helper()
	if record.RootID != rootID || record.TaskID != operationID || record.RegistrationSHA256 == "" {
		t.Fatalf("launch binding = %+v", record)
	}
}

func requireControlLifetimeRegistrationDigest(t *testing.T, digest string, record *lifetimerecord.LifetimeRegistrationRecord) {
	t.Helper()
	want := digestControlLifetimeRecord(t, record)
	if digest != want {
		t.Fatalf("registration digest = %q, want %q", digest, want)
	}
}

func requireControlLifetimeTermination(t *testing.T, record *lifetimerecord.LifetimeTerminationRecord) {
	t.Helper()
	if record.LaunchCount != 1 || !record.ScopeEmpty {
		t.Fatalf("termination = %+v", record)
	}
}

func requireControlLifetimeTerminationPresent(t *testing.T, present bool) {
	t.Helper()
	if !present {
		t.Fatal("generic control lifetime did not report termination")
	}
}

func requireControlLifetimeRecordNames(t *testing.T, control *ControlDir) {
	t.Helper()
	for _, name := range []string{
		controlpath.IntentName,
		controlpath.RegistrationName,
		controlpath.WorkerName,
		controlpath.WorkerWaitName,
		controlpath.LaunchName(1),
		controlpath.TerminationName,
	} {
		if _, err := os.Stat(filepath.Join(control.dir, name)); err != nil {
			t.Fatalf("canonical record %q missing: %v", name, err)
		}
	}
}

func digestControlLifetimeRecord[T interface {
	lifetimerecord.LifetimeRegistrationRecord | *lifetimerecord.LifetimeRegistrationRecord | lifetimerecord.LifetimeWorkerRecord | *lifetimerecord.LifetimeWorkerRecord
}](t *testing.T, record T) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	return taskdigest.ComputeSHA256(data)
}

func controlLifetimeIntPointer(value int) *int {
	return &value
}

// A create-once lifetime winner that differs from the candidate is an
// identity mismatch only once the records it was compared from are proven;
// until then the comparison is uncertain and carries no record.
func TestControlLifetimeWinnerMismatchFollowsItsProof(t *testing.T) {
	store, lifetime, _, _, _ := waitedControlLifetime(t)
	deadline, err := time.Parse(time.RFC3339Nano, lifetime.identity.DeadlineText())
	testassert.Must(t, err)
	records := map[string]func() (bool, error){
		"intent": func() (bool, error) {
			record, err := lifetime.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
				ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
				ScopePlan: "different-plan", BootID: "conflict-boot", Deadline: deadline,
			})
			return record != nil, err
		},
		"worker": func() (bool, error) {
			record, err := lifetime.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 2102, ProcessStart: "conflict-start", BootID: "conflict-boot"})
			return record != nil, err
		},
	}
	for label, record := range records {
		clear := failControlProof(t, store)
		returned, err := record()
		clear()
		if returned || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("%s over an unproven different winner = record %v, %v; want uncertain durability, not an identity mismatch", label, returned, err)
		}
		returned, err = record()
		if returned || !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("%s over a proven different winner = record %v, %v; want an identity mismatch", label, returned, err)
		}
	}
}

// A lifetime record whose content does not bind to this lifetime is refused
// only once the records it was read beside are proven; until then the
// refusal is uncertain durability, not an identity mismatch.
func TestLifetimeRecordContentMismatchFollowsItsProof(t *testing.T) {
	store, lifetime, worker, _, _ := waitedControlLifetime(t)
	foreign := *worker
	foreign.BootID = "foreign-boot"
	data, err := controlrecord.MarshalCanonical(foreign)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(lifetime.control.dir, controlpath.WorkerName), data, 0o600))

	clear := failControlProof(t, store)
	record, err := lifetime.ReadLifetimeWorkerContext(t.Context())
	clear()
	if record != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign worker over unproven records = %+v, %v; want uncertain durability, not an identity mismatch", record, err)
	}
	record, err = lifetime.ReadLifetimeWorkerContext(t.Context())
	if record != nil || !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("foreign worker over proven records = %+v, %v; want an identity mismatch", record, err)
	}
}

func requireRefusalFollowsProof(t *testing.T, label string, refusal error, refuse func() error, fail func() (clear func())) {
	t.Helper()
	clear := fail()
	err := refuse()
	clear()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, refusal) {
		t.Fatalf("%s over unproven records = %v; want uncertain durability, not %v", label, err, refusal)
	}
	if err = refuse(); !errors.Is(err, refusal) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s over proven records = %v, want %v", label, err, refusal)
	}
}

// A launch refused because the lifetime terminated is refused only once the
// termination it read is proven; until then the refusal is uncertain.
func TestLifetimeTerminalRefusalFollowsItsProof(t *testing.T) {
	store, lifetime, _, _, _ := waitedControlLifetime(t)
	_, err := lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	fail := func() func() { return failControlProof(t, store) }
	requireRefusalFollowsProof(t, "launch after termination", task.ErrTerminalTask, func() error {
		_, launchErr := lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2103, ProcessStart: "refused-start", PGID: 2103})
		return launchErr
	}, fail)
	requireRefusalFollowsProof(t, "launch permission after termination", task.ErrTerminalTask, func() error {
		return lifetime.WithLifetimeLaunchPermissionContext(t.Context(), func(*ControlTransaction) error {
			return errors.New("launch permitted after termination")
		})
	}, fail)
}

// Launch permission refused by an unlaunched fence is refused only once the
// fence it read is proven.
func TestLifetimeUnlaunchedRefusalFollowsItsProof(t *testing.T) {
	deadline := time.Date(2026, time.March, 2, 3, 4, 5, 0, time.UTC)
	store, control, operation := newWorkspaceControlLifetime(t, deadline)
	_, err := operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
	testassert.Must(t, err)
	fail := func() func() {
		store.SetFaultInjector(prooffixture.Fail(nil, []string{control.dir}))
		return func() { store.SetFaultInjector(nil) }
	}
	requireRefusalFollowsProof(t, "launch permission after the fence", lifetimerecord.ErrLifetimeUnlaunched, func() error {
		return operation.WithLifetimeLaunchPermissionContext(t.Context(), func(*ControlTransaction) error {
			return errors.New("launch permitted after the fence")
		})
	}, fail)
}

// A worker, wait or termination whose registration is missing is refused as
// an identity mismatch only once the records it read are proven.
func TestLifetimeMissingRegistrationRefusalFollowsItsProof(t *testing.T) {
	store, lifetime, _, _, _ := waitedControlLifetime(t)
	_, err := lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	testassert.Must(t, os.Remove(filepath.Join(lifetime.control.dir, controlpath.RegistrationName)))
	fail := func() func() { return failControlProof(t, store) }
	requireRefusalFollowsProof(t, "worker without registration", taskfault.ErrIdentityMismatch, func() error {
		_, readErr := lifetime.ReadLifetimeWorkerContext(t.Context())
		return readErr
	}, fail)
	requireRefusalFollowsProof(t, "termination without registration", taskfault.ErrIdentityMismatch, func() error {
		_, readErr := lifetime.ReadLifetimeTerminationContext(t.Context())
		return readErr
	}, fail)
	requireRefusalFollowsProof(t, "wait without registration", taskfault.ErrIdentityMismatch, func() error {
		_, readErr := lifetime.ReadLifetimeWorkerWaitContext(t.Context())
		return readErr
	}, fail)
}

// A lifetime record that exists but cannot be decoded is an evidence fault
// on that content, released only once the record is proven; a failed proof
// carries no class beside it.
func TestLifetimeUndecodableRecordFaultFollowsItsProof(t *testing.T) {
	store, lifetime, _, _, _ := waitedControlLifetime(t)
	testassert.Must(t, os.WriteFile(filepath.Join(lifetime.control.dir, controlpath.WorkerName), []byte(`{"undecodable":`+"\n"), 0o600))
	fail := func() func() { return failControlProof(t, store) }
	requireRefusalFollowsProof(t, "undecodable worker", task.ErrEvidenceFault, func() error {
		_, readErr := lifetime.ReadLifetimeWorkerContext(t.Context())
		return readErr
	}, fail)
}

// A launch inventory refused for a listed name, malformed or past a gap, is
// refused only once that listing is proven; a crash can still remove the
// listed link. The unlaunched seal reads only absences before the inventory,
// so its malformed-name refusal rests on the listing alone; it reads the
// lowest listed record instead of checking contiguity.
func TestLifetimeLaunchInventoryRefusalFollowsItsProof(t *testing.T) {
	for _, listed := range []struct {
		label, name string
		seal        bool
	}{
		{"malformed launch name", "lifetime-launch-12.json", true},
		{"launch past a gap", controlpath.LaunchName(2), false},
	} {
		t.Run(listed.label, func(t *testing.T) {
			store, lifetime, _, _, _ := waitedControlLifetime(t)
			testassert.Must(t, os.WriteFile(filepath.Join(lifetime.control.dir, listed.name), []byte("{}\n"), 0o600))
			fail := func() func() { return failControlProof(t, store) }
			requireRefusalFollowsProof(t, "launch over "+listed.label, taskfault.ErrIdentityMismatch, func() error {
				_, launchErr := lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2103, ProcessStart: "listed-start", PGID: 2103})
				return launchErr
			}, fail)
			if !listed.seal {
				return
			}
			deadline := time.Date(2026, time.March, 2, 3, 4, 5, 0, time.UTC)
			sealStore, control, operation := newWorkspaceControlLifetime(t, deadline)
			testassert.Must(t, os.WriteFile(filepath.Join(control.dir, listed.name), []byte("{}\n"), 0o600))
			requireRefusalFollowsProof(t, "unlaunched seal over "+listed.label, taskfault.ErrIdentityMismatch, func() error {
				_, sealErr := operation.sealLifetimeUnlaunchedContextWithNow(t.Context(), func() time.Time { return deadline.Add(time.Hour) })
				return sealErr
			}, func() func() {
				sealStore.SetFaultInjector(prooffixture.Fail(nil, []string{control.dir}))
				return func() { sealStore.SetFaultInjector(nil) }
			})
		})
	}
}
