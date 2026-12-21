package closure

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

type closureTestRecords struct {
	evidence   lifetimeclosure.LifetimeEvidence
	fence      *lifetimerecord.LifetimeUnlaunchedRecord
	fenceErr   error
	waitErr    error
	reads      []string
	fenceReads int
}

func (r *closureTestRecords) ReadLifetimeIntentContext(context.Context) (*lifetimerecord.LifetimeIntentRecord, error) {
	r.reads = append(r.reads, "intent")
	return r.evidence.Intent, nil
}

func (r *closureTestRecords) ReadLifetimeRegistrationContext(context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	r.reads = append(r.reads, "registration")
	return r.evidence.Registration, nil
}

func (r *closureTestRecords) ReadLifetimeWorkerContext(context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	r.reads = append(r.reads, "worker")
	return r.evidence.Worker, nil
}

func (r *closureTestRecords) ReadLifetimeWorkerWaitContext(context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	r.reads = append(r.reads, "wait")
	return r.evidence.WorkerWait, r.waitErr
}

func (r *closureTestRecords) ReadLifetimeLaunchesContext(context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	r.reads = append(r.reads, "launches")
	return r.evidence.Launches, nil
}

func (r *closureTestRecords) ReadLifetimeTerminationContext(context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	r.reads = append(r.reads, "termination")
	return r.evidence.Termination, nil
}

func (r *closureTestRecords) ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	r.fenceReads++
	if r.fenceErr != nil {
		return nil, r.fenceErr
	}
	if r.fence == nil {
		return nil, os.ErrNotExist
	}
	return r.fence, nil
}

type closureHashRecord interface {
	lifetimerecord.LifetimeIntentRecord | lifetimerecord.LifetimeRegistrationRecord | lifetimerecord.LifetimeWorkerRecord |
		lifetimerecord.LifetimeWorkerWaitRecord | lifetimerecord.LifetimeTerminationRecord | lifetimerecord.LifetimeUnlaunchedRecord | []lifetimerecord.LifetimeLaunchRecord
}

func closureTestHash[T closureHashRecord](t *testing.T, record T) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	return taskdigest.ComputeSHA256(data)
}

func newClosureTestRecords(t *testing.T, family string) *closureTestRecords {
	t.Helper()
	intent := lifetimerecord.LifetimeIntentRecord{
		SchemaVersion: task.SchemaVersion, RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID,
		OwnerKind: family, OwnerSHA256: taskdigest.ComputeSHA256([]byte("closure-owner")),
		ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact,
		ScopePlan: "closure-plan", BootID: "closure-boot",
		Deadline: "2026-10-16T12:00:00Z", CreatedAt: "2026-10-16T11:00:00Z",
	}
	registration := lifetimerecord.LifetimeRegistrationRecord{
		SchemaVersion: intent.SchemaVersion, RootID: intent.RootID, TaskID: intent.TaskID,
		OwnerKind: intent.OwnerKind, OwnerSHA256: intent.OwnerSHA256,
		ScopeKind: intent.ScopeKind, Assurance: intent.Assurance, ScopeID: "closure-scope",
		BootID: intent.BootID, Deadline: intent.Deadline, CreatedAt: "2026-10-16T11:01:00Z",
	}
	registrationHash := closureTestHash(t, registration)
	worker := lifetimerecord.LifetimeWorkerRecord{
		SchemaVersion: task.SchemaVersion, RootID: intent.RootID, TaskID: intent.TaskID,
		RegistrationSHA256: registrationHash, PID: 321, ProcessStart: "native:321",
		BootID: intent.BootID, StartedAt: "2026-10-16T11:02:00Z",
	}
	exitCode := 0
	wait := lifetimerecord.LifetimeWorkerWaitRecord{
		SchemaVersion: task.SchemaVersion, RootID: intent.RootID, TaskID: intent.TaskID,
		RegistrationSHA256: registrationHash, WorkerSHA256: closureTestHash(t, worker),
		ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitSuccess, ExitCode: &exitCode,
		ObservedAt: "2026-10-16T11:03:00Z",
	}
	termination := lifetimerecord.LifetimeTerminationRecord{
		SchemaVersion: task.SchemaVersion, RootID: intent.RootID, TaskID: intent.TaskID,
		RegistrationSHA256: registrationHash, LaunchSetSHA256: closureTestHash(t, []lifetimerecord.LifetimeLaunchRecord{}),
		Cause: lifetimerecord.LifetimeTerminationCompleted, ScopeEmpty: true, ObservedAt: "2026-10-16T11:04:00Z",
	}
	return &closureTestRecords{evidence: lifetimeclosure.LifetimeEvidence{
		Intent: &intent, Registration: &registration, Worker: &worker, WorkerWait: &wait, Termination: &termination,
	}}
}

func TestClosureProofPreservesCanonicalHashesAcrossRecordFamilies(t *testing.T) {
	for _, family := range []string{lifetimerecord.LifetimeOwnerTask, lifetimerecord.LifetimeOwnerInspection, lifetimerecord.LifetimeOwnerWorkspace} {
		t.Run(family, func(t *testing.T) {
			records := newClosureTestRecords(t, family)
			proof, err := ReadAuxiliaryClosureProof(t.Context(), records)
			if err != nil || !proof.Closed() || proof.Kind() != lifetimeclosure.LifetimeClosureRegisteredNative {
				t.Fatalf("native closure = %+v err=%v", proof, err)
			}
			if proof.TerminationSHA256() != closureTestHash(t, *records.evidence.Termination) ||
				proof.WorkerWaitSHA256() != closureTestHash(t, *records.evidence.WorkerWait) || proof.UnlaunchedSHA256() != "" {
				t.Fatalf("native closure hashes = %+v", proof)
			}
			// A closed native proof confirms the fence is absent, after the
			// native records were read in dependency order.
			if records.fenceReads != 1 || !slices.Equal(records.reads, []string{"wait", "termination", "launches", "worker", "registration", "intent"}) {
				t.Fatalf("record read order=%v fence reads=%d", records.reads, records.fenceReads)
			}
			if proof.TerminationCause() != lifetimerecord.LifetimeTerminationCompleted {
				t.Fatalf("native closure cause = %q", proof.TerminationCause())
			}
			saved := proof
			records.evidence.Termination.Cause = lifetimerecord.LifetimeTerminationRequested
			if proof != saved || proof.TerminationCause() != lifetimerecord.LifetimeTerminationCompleted ||
				proof.TerminationSHA256() == closureTestHash(t, *records.evidence.Termination) {
				t.Fatal("record mutation changed the immutable closure projection")
			}
		})
	}
}

func TestClosureProofRejectsMixedFamilyEvidenceBeforeFence(t *testing.T) {
	records := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerWorkspace)
	records.evidence.Intent.OwnerKind = lifetimerecord.LifetimeOwnerInspection
	proof, err := ReadAuxiliaryClosureProof(t.Context(), records)
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, taskfault.ErrIdentityMismatch) || proof.Closed() {
		t.Fatalf("mixed family closure = %+v err=%v", proof, err)
	}
	if records.fenceReads != 0 {
		t.Fatal("invalid native evidence fell through to an unlaunched fence")
	}
}

func TestClosureProofDoesNotInferWaitOrTermination(t *testing.T) {
	for _, missing := range []string{"wait", "termination"} {
		t.Run(missing, func(t *testing.T) {
			records := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerInspection)
			if missing == "wait" {
				records.evidence.WorkerWait = nil
			} else {
				records.evidence.Termination = nil
			}
			proof, err := ReadAuxiliaryClosureProof(t.Context(), records)
			if !errors.Is(err, ErrProofPending) || proof.Closed() || proof != (ClosureProof{}) || records.fenceReads != 1 {
				t.Fatalf("missing %s: proof=%+v err=%v fence reads=%d", missing, proof, err, records.fenceReads)
			}
		})
	}
}

func TestClosureProofExposesValidatedTerminationCause(t *testing.T) {
	for _, cause := range []string{
		lifetimerecord.LifetimeTerminationBudget, lifetimerecord.LifetimeTerminationRequested,
		lifetimerecord.LifetimeTerminationRecovery, lifetimerecord.LifetimeTerminationCompleted,
	} {
		t.Run(cause, func(t *testing.T) {
			records := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerTask)
			records.evidence.Termination.Cause = cause
			proof, err := ReadClosureProof(t.Context(), records)
			if err != nil || !proof.Closed() || proof.TerminationCause() != cause ||
				proof.TerminationSHA256() != closureTestHash(t, *records.evidence.Termination) {
				t.Fatalf("closure cause = %q proof=%+v err=%v", proof.TerminationCause(), proof, err)
			}
		})
	}
	records := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerTask)
	records.evidence.Termination.Cause = "deadline"
	proof, err := ReadClosureProof(t.Context(), records)
	if !errors.Is(err, taskfault.ErrInvalidEnum) || proof != (ClosureProof{}) {
		t.Fatalf("invalid cause proof=%+v err=%v", proof, err)
	}
}

func TestClosureProofPreservesRecoveryDisposition(t *testing.T) {
	records := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerInspection)
	records.evidence = lifetimeclosure.LifetimeEvidence{Intent: records.evidence.Intent}
	absence, err := lifetimeclosure.NewLifetimeWorkerAbsence(records.evidence, lifetimerecord.LifetimeAbsenceUnregisteredDisposed,
		records.evidence.Intent.BootID, time.Date(2026, time.October, 16, 11, 5, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	records.evidence.WorkerWait = &absence
	proof, err := ReadClosureProof(t.Context(), records)
	if err != nil || !proof.Closed() || proof.Kind() != lifetimeclosure.LifetimeClosureUnregisteredRecovered ||
		proof.WorkerWaitSHA256() != closureTestHash(t, absence) || proof.TerminationSHA256() != "" || proof.TerminationCause() != "" ||
		proof.UnlaunchedSHA256() != "" {
		t.Fatalf("unregistered closure = %+v err=%v", proof, err)
	}
}

func TestAuxiliaryClosureProofKeepsFenceSeparateFromNativeClosure(t *testing.T) {
	for _, family := range []string{lifetimerecord.LifetimeOwnerInspection, lifetimerecord.LifetimeOwnerWorkspace} {
		t.Run(family, func(t *testing.T) {
			fence := lifetimerecord.LifetimeUnlaunchedRecord{
				SchemaVersion: task.SchemaVersion, RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID,
				OwnerKind: family, OwnerSHA256: taskdigest.ComputeSHA256([]byte("fenced-owner")),
				Deadline: "2026-10-16T12:00:00Z", Cause: lifetimerecord.LifetimeUnlaunchedCauseDeadlineExpired, ObservedAt: "2026-10-16T12:01:00Z",
			}
			if err := lifetimerecord.ValidateLifetimeUnlaunchedRecord(&fence); err != nil {
				t.Fatal(err)
			}
			records := &closureTestRecords{fence: &fence}
			proof, err := ReadAuxiliaryClosureProof(t.Context(), records)
			if err != nil || !proof.Closed() || proof.Kind() != "" || proof.TerminationSHA256() != "" ||
				proof.WorkerWaitSHA256() != "" || proof.UnlaunchedSHA256() != closureTestHash(t, fence) {
				t.Fatalf("fence closure = %+v err=%v", proof, err)
			}
		})
	}
}

func TestAuxiliaryClosureProofPreservesMarkedAbsence(t *testing.T) {
	for _, cause := range []error{task.ErrEvidenceFault, taskfault.ErrIdentityMismatch, context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			fault := errors.Join(os.ErrNotExist, cause)
			records := &closureTestRecords{fenceErr: fault}
			proof, err := ReadAuxiliaryClosureProof(t.Context(), records)
			if !errors.Is(err, fault) || errors.Is(err, ErrProofPending) || proof.Closed() {
				t.Fatalf("marked fence absence = %+v err=%v", proof, err)
			}
			records.waitErr = fault
			records.fenceReads = 0
			proof, err = ReadAuxiliaryClosureProof(t.Context(), records)
			if !errors.Is(err, fault) || proof.Closed() || records.fenceReads != 0 {
				t.Fatalf("marked Wait absence = %+v err=%v fence reads=%d", proof, err, records.fenceReads)
			}
		})
	}
}

func TestClosureProofHonorsCanceledReader(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	records := &closureTestRecords{}
	proof, err := ReadAuxiliaryClosureProof(ctx, records)
	if !errors.Is(err, context.Canceled) || proof.Closed() || len(records.reads) != 0 || records.fenceReads != 0 {
		t.Fatalf("canceled proof=%+v err=%v reads=%v fence reads=%d", proof, err, records.reads, records.fenceReads)
	}
}

// A fence beside a closed native lifetime is a contradiction: the fence writer
// and launch permission exclude each other, so the native proof is not trusted.
func TestAuxiliaryClosureProofReportsFenceBesideClosedNativeLifetime(t *testing.T) {
	records := newClosureTestRecords(t, lifetimerecord.LifetimeOwnerWorkspace)
	fence := lifetimerecord.LifetimeUnlaunchedRecord{
		SchemaVersion: task.SchemaVersion, RootID: records.evidence.Intent.RootID, TaskID: records.evidence.Intent.TaskID,
		OwnerKind: lifetimerecord.LifetimeOwnerWorkspace, OwnerSHA256: taskdigest.ComputeSHA256([]byte("fenced-owner")),
		Deadline: "2026-10-16T12:00:00Z", Cause: lifetimerecord.LifetimeUnlaunchedCauseDeadlineExpired, ObservedAt: "2026-10-16T12:01:00Z",
	}
	records.fence = &fence
	proof, err := ReadAuxiliaryClosureProof(t.Context(), records)
	if !errors.Is(err, task.ErrEvidenceFault) || proof.Closed() {
		t.Fatalf("fence beside closed native lifetime = %+v err=%v; want an evidence fault", proof, err)
	}
}

type durableClosureTestRecords struct {
	*closureTestRecords
	acknowledgeErr   error
	acknowledgements int
}

func (r *durableClosureTestRecords) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	return guardianrecordfixture.Prove(ctx, r, accept, func() error {
		r.acknowledgements++
		return r.acknowledgeErr
	})
}

// A closed proof authorizes a durable change only after its records are
// acknowledged durable; a failed acknowledgement yields no proof. A pending
// closure authorizes nothing, so it is not acknowledged.
func TestDurableClosureProofAcknowledgesClosedRecords(t *testing.T) {
	records := &durableClosureTestRecords{closureTestRecords: newClosureTestRecords(t, lifetimerecord.LifetimeOwnerTask)}
	durable, err := ReadDurableClosureProof(t.Context(), records)
	proof, proofErr := durable.Proof()
	if err != nil || proofErr != nil || !proof.Closed() || records.acknowledgements != 1 {
		t.Fatalf("durable proof = %+v, %v/%v after %d acknowledgements; want closed after 1", proof, err, proofErr, records.acknowledgements)
	}

	records = &durableClosureTestRecords{
		closureTestRecords: newClosureTestRecords(t, lifetimerecord.LifetimeOwnerTask),
		acknowledgeErr:     prooferr.ErrUncertainDurability,
	}
	durable, err = ReadDurableClosureProof(t.Context(), records)
	if _, proofErr = durable.Proof(); !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(proofErr, task.ErrInvalidPermit) {
		t.Fatalf("unacknowledged proof = %v, %v; want uncertain durability and an unusable proof", err, proofErr)
	}

	records = &durableClosureTestRecords{closureTestRecords: newClosureTestRecords(t, lifetimerecord.LifetimeOwnerTask)}
	records.evidence.WorkerWait = nil
	if _, err = ReadDurableClosureProof(t.Context(), records); !errors.Is(err, ErrProofPending) || records.acknowledgements != 0 {
		t.Fatalf("pending proof = %v after %d acknowledgements; want pending without acknowledgement", err, records.acknowledgements)
	}
}
