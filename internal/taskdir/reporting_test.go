package taskdir

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

// A lifetime read returns its records only once proven: a failed final proof
// returns nothing with the error, and a retry returns the records.
func TestControlLifetimeReadsReturnNothingWithAFailedProof(t *testing.T) {
	store, lifetime, _, _, _ := waitedControlLifetime(t)
	_, err := lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2102, ProcessStart: "conflict-launch", PGID: 2102})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)

	clear := failControlProof(t, store)
	launches, launchErr := lifetime.ReadLifetimeLaunchesContext(t.Context())
	termination, terminationErr := lifetime.ReadLifetimeTerminationContext(t.Context())
	clear()
	if launches != nil || !errors.Is(launchErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("launches with a failed proof = %+v, %v; want none and uncertain durability", launches, launchErr)
	}
	if termination != nil || !errors.Is(terminationErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("termination with a failed proof = %+v, %v; want none and uncertain durability", termination, terminationErr)
	}

	launches, err = lifetime.ReadLifetimeLaunchesContext(t.Context())
	if err != nil || len(launches) != 1 || launches[0].Sequence != 1 {
		t.Fatalf("launches after the proof recovered = %+v, %v", launches, err)
	}
	termination, err = lifetime.ReadLifetimeTerminationContext(t.Context())
	if err != nil || termination == nil || termination.Cause != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("termination after the proof recovered = %+v, %v", termination, err)
	}
}

// A reporting lifetime handle reads the same records as the acting one and
// issues no proof, so it cannot fail on one; the acting handle still does.
func TestReportingControlLifetimeReadsIssueNoProof(t *testing.T) {
	store, lifetime, worker, _, wait := waitedControlLifetime(t)
	_, err := lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2102, ProcessStart: "conflict-launch", PGID: 2102})
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	testassert.Must(t, err)
	probe := prooffixture.Report("directory", "parent")
	store.SetFaultInjector(probe)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	report := lifetime.Reporting()
	if _, err = report.ReadLifetimeIntentContext(t.Context()); err != nil {
		t.Fatalf("reported intent: %v", err)
	}
	if _, err = report.ReadLifetimeRegistrationContext(t.Context()); err != nil {
		t.Fatalf("reported registration: %v", err)
	}
	if got, readErr := report.ReadLifetimeWorkerContext(t.Context()); readErr != nil || !reflect.DeepEqual(got, worker) {
		t.Fatalf("reported worker = %+v, %v", got, readErr)
	}
	if got, readErr := report.ReadLifetimeWorkerWaitContext(t.Context()); readErr != nil || !reflect.DeepEqual(got, wait) {
		t.Fatalf("reported wait = %+v, %v", got, readErr)
	}
	if got, readErr := report.ReadLifetimeLaunchesContext(t.Context()); readErr != nil || len(got) != 1 {
		t.Fatalf("reported launches = %+v, %v", got, readErr)
	}
	if got, readErr := report.ReadLifetimeTerminationContext(t.Context()); readErr != nil || got.Cause != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("reported termination = %+v, %v", got, readErr)
	}
	if _, err = report.ReadLifetimeUnlaunchedContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("reported unlaunched fence = %v, want absent", err)
	}
	if len(probe.Events()) != 0 {
		t.Fatalf("lifetime report reached barriers %v; want none", probe.Events())
	}
	if _, err = lifetime.ReadLifetimeWorkerWaitContext(t.Context()); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("acting read with a failed proof = %v; want uncertain durability", err)
	}
}

// A reporting lifetime handle describes records and changes none: every
// write method refuses, and the journal holds what it held. Every exported
// method is classified here, so a new writer cannot be left untested.
func TestReportingControlLifetimeRefusesEveryWrite(t *testing.T) {
	_, lifetime, worker, workerDigest, _ := waitedControlLifetime(t)
	before, err := lifetime.control.RecordNamesContext(t.Context())
	testassert.Must(t, err)
	writes := reportingLifetimeWrites(t, lifetime.Reporting(), worker.PID, workerDigest)
	methods := reflect.TypeFor[*ControlLifetime]()
	for index := range methods.NumMethod() {
		name := methods.Method(index).Name
		write, writer := writes[name]
		if writer == slices.Contains(reportingLifetimeReads, name) {
			t.Fatalf("ControlLifetime.%s must be classified as exactly one of write or read", name)
		}
		if !writer {
			continue
		}
		if writeErr := write(); !errors.Is(writeErr, ErrReportLifetime) || !errors.Is(writeErr, task.ErrInvalidPermit) {
			t.Fatalf("%s through a reporting handle = %v; want the report refusal", name, writeErr)
		}
	}
	after, err := lifetime.control.RecordNamesContext(t.Context())
	testassert.Must(t, err)
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		t.Fatalf("a reporting handle changed the journal: %v -> %v", before, after)
	}
	if _, err = lifetime.RecordLifetimeLaunchContext(t.Context(), lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2102, ProcessStart: "conflict-launch", PGID: 2102}); err != nil {
		t.Fatalf("the acting handle lost its write: %v", err)
	}
}

// reportingLifetimeReads names the exported methods a reporting handle keeps:
// they write no record and mint no durable proof.
var reportingLifetimeReads = []string{
	"Reporting", "AcquireLifetimeOwner", "TransactionReader",
	"ReadLifetimeIntent", "ReadLifetimeIntentContext",
	"ReadLifetimeRegistration", "ReadLifetimeRegistrationContext",
	"LifetimeRegistrationDigest", "LifetimeRegistrationDigestContext",
	"ReadLifetimeWorker", "ReadLifetimeWorkerContext",
	"ReadLifetimeWorkerWait", "ReadLifetimeWorkerWaitContext",
	"ReadLifetimeLaunches", "ReadLifetimeLaunchesContext",
	"ReadLifetimeTermination", "ReadLifetimeTerminationContext",
	"HasTerminatedLifetime", "HasTerminatedLifetimeContext",
	"ReadLifetimeUnlaunchedContext",
}

// reportingLifetimeWrites calls every method that writes a record or mints a
// durable proof, keyed by method name, with facts the acting handle accepts.
func reportingLifetimeWrites(t *testing.T, report *ControlLifetime, workerPID int, workerDigest string) map[string]func() error {
	t.Helper()
	ctx := t.Context()
	deadline := time.Now().UTC().Add(time.Hour)
	intent := lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "conflict-plan", BootID: "conflict-boot", Deadline: deadline,
	}
	registration := lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "conflict-group", BootID: "conflict-boot", Deadline: deadline,
	}
	workerFacts := lifetimefacts.LifetimeWorkerFacts{PID: workerPID, ProcessStart: "conflict-start", BootID: "conflict-boot"}
	wait := lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: workerDigest, ChildPID: workerPID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: controlLifetimeIntPointer(0),
	}
	launch := lifetimefacts.LifetimeLaunchFacts{Sequence: 1, PID: 2102, ProcessStart: "conflict-launch", PGID: 2102}
	noop := func(*ControlTransaction) error { return nil }
	return map[string]func() error{
		"RecordLifetimeIntent":              func() error { _, err := report.RecordLifetimeIntent(intent); return err },
		"RecordLifetimeIntentContext":       func() error { _, err := report.RecordLifetimeIntentContext(ctx, intent); return err },
		"RecordLifetimeRegistration":        func() error { _, err := report.RecordLifetimeRegistration(registration); return err },
		"RecordLifetimeRegistrationContext": func() error { _, err := report.RecordLifetimeRegistrationContext(ctx, registration); return err },
		"RecordLifetimeWorker":              func() error { _, err := report.RecordLifetimeWorker(workerFacts); return err },
		"RecordLifetimeWorkerContext":       func() error { _, err := report.RecordLifetimeWorkerContext(ctx, workerFacts); return err },
		"RecordLifetimeWorkerWait":          func() error { _, err := report.RecordLifetimeWorkerWait(wait); return err },
		"RecordLifetimeWorkerWaitContext":   func() error { _, err := report.RecordLifetimeWorkerWaitContext(ctx, wait); return err },
		"RecordLifetimeWorkerAbsenceContext": func() error {
			_, err := report.RecordLifetimeWorkerAbsenceContext(ctx, "", "conflict-boot")
			return err
		},
		"RecordLifetimeLaunch":        func() error { _, err := report.RecordLifetimeLaunch(launch); return err },
		"RecordLifetimeLaunchContext": func() error { _, err := report.RecordLifetimeLaunchContext(ctx, launch); return err },
		"RecordLifetimeTermination": func() error {
			_, err := report.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationBudget)
			return err
		},
		"RecordLifetimeTerminationContext": func() error {
			_, err := report.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationBudget)
			return err
		},
		"SealLifetimeUnlaunchedContext": func() error { _, err := report.SealLifetimeUnlaunchedContext(ctx); return err },
		"LoadDurableLifetimeEvidenceContext": func() error {
			_, err := report.LoadDurableLifetimeEvidenceContext(ctx, func(lifetimeclosure.LifetimeEvidence) error { return nil })
			return err
		},
		"WithLifetimeLaunchPermissionContext": func() error { return report.WithLifetimeLaunchPermissionContext(ctx, noop) },
		"WithLifetimeLaunchPermissionOrReplayContext": func() error {
			return report.WithLifetimeLaunchPermissionOrReplayContext(ctx, noop, noop)
		},
	}
}
