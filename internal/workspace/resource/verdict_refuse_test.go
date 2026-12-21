package resource

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/attachment"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/baselinekey"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capturefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/captureindex"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/removal"
	usepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/reservation"
)

// seedResourceRecordForTest stores record under name in the resource journal
// without the checks of its writer, as a damaged journal would hold it.
func seedResourceRecordForTest(t *testing.T, resource *Resource, name string, record any) {
	t.Helper()
	err := resource.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(name, record)
		return putErr
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Each refusal family of the resource journal decides its
// verdict from the records its transaction read, so the verdict follows their
// proof: uncertain durability alone while the proof fails, the verdict once it
// succeeds.
func TestResourceJournalVerdictFamiliesFollowTheirProof(t *testing.T) {
	store, resource, request := journalfixture.Open(t, EstablishResource)
	defer journalfixture.Close(t, resource)
	other := journaltest.ID('9')
	action := journaltest.ID('5')
	seedResourceRecordForTest(t, resource, "release-"+action+".json", releasecontract.ReleaseAction{SchemaVersion: task.SchemaVersion, WorkspaceID: other, ID: action, BudgetNanos: 1})
	seedResourceRecordForTest(t, resource, usepolicy.Name(1), usecontract.Reservation{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, Sequence: 2, Subject: usecontract.Subject{Kind: usecontract.SubjectOperation, ID: action, SHA256: journaltest.SHA('5')}})
	seedResourceRecordForTest(t, resource, removal.ReceiptName, releasecontract.RemovedRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: other, OperationID: action})
	seedResourceRecordForTest(t, resource, forget.ReceiptName, forgetcontract.ForgottenRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: other, OperationID: action})

	families := map[string]struct {
		store   *taskdir.Store
		verdict error
		call    func() error
	}{
		"release action": {store, taskfault.ErrIdentityMismatch, func() error {
			_, err := resource.ReadReleaseAction(t.Context(), action)
			return err
		}},
		"reservation": {store, taskfault.ErrIdentityMismatch, func() error {
			_, err := resource.ReservationAt(t.Context(), 1)
			return err
		}},
		"removed": {store, taskfault.ErrIdentityMismatch, func() error {
			_, err := resource.Removed(t.Context())
			return err
		}},
		"forgotten": {store, taskfault.ErrIdentityMismatch, func() error {
			_, err := resource.Forgotten(t.Context())
			return err
		}},
	}
	for name, family := range families {
		t.Run(name, func(t *testing.T) {
			family.store.SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
			err := family.call()
			family.store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, family.verdict) {
				t.Fatalf("verdict over a failed proof = %v; want uncertain durability and no %v", err, family.verdict)
			}
			if err = family.call(); !errors.Is(err, family.verdict) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("verdict after the proof recovered = %v; want %v", err, family.verdict)
			}
		})
	}
}

// A stored record that fails its own validation is an evidence fault only
// once the transaction that read it proved it.
func TestStoredRecordValidationFollowsItsProof(t *testing.T) {
	store, resource, request := journalfixture.Open(t, EstablishResource)
	defer journalfixture.Close(t, resource)
	seedResourceRecordForTest(t, resource, removal.ReceiptName, releasecontract.RemovedRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: "not-a-task-id"})
	seedResourceRecordForTest(t, resource, usepolicy.Name(1), usecontract.Reservation{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, Sequence: 1, Subject: usecontract.Subject{Kind: "unknown"}})
	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	operationID := journaltest.ID('f')
	candidate := capturefixture.Candidate(resource.Request().WorkspaceID, source, usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}, operationID)
	candidate.BaseOID = strings.Repeat("d", 40)
	seedResourceRecordForTest(t, resource, captureindex.CandidateName(operationID), candidate)
	readers := map[string]func() error{
		"removed": func() error {
			_, err := resource.Removed(t.Context())
			return err
		},
		"reservation subject": func() error {
			_, err := resource.ReservationAt(t.Context(), 1)
			return err
		},
		"candidate against its source": func() error {
			_, err := resource.CaptureCandidate(t.Context(), operationID)
			return err
		},
	}
	for name, read := range readers {
		t.Run(name, func(t *testing.T) {
			store.SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
			err := read()
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("invalid stored record over a failed proof = %v; want uncertain durability alone", err)
			}
			if err = read(); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("invalid stored record after the proof recovered = %v; want an evidence fault", err)
			}
		})
	}
}

// The absence of a record that a transaction's earlier reads require is a
// verdict on those reads, so it follows their proof.
func TestRequiredRecordAbsenceFollowsItsProof(t *testing.T) {
	store, resource, _ := journalfixture.Open(t, EstablishResource)
	defer journalfixture.Close(t, resource)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	sourceless := journaltest.ID('f')
	seedResourceRecordForTest(t, resource, captureindex.CandidateName(sourceless), capturefixture.Candidate(resource.Request().WorkspaceID, gitfixture.Source(t), subject, sourceless))
	orphaned := journaltest.ID('9')
	claimed := capturefixture.Candidate(resource.Request().WorkspaceID, gitfixture.Source(t), subject, orphaned)
	seedResourceRecordForTest(t, resource, captureindex.ReceiptName(orphaned), capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: orphaned, Subject: subject,
		Status: "captured", Candidate: &claimed, TerminationSHA256: journaltest.SHA('g'), WorkerWaitSHA256: journaltest.SHA('h'),
	})
	readers := map[string]func() error{
		"source of a stored candidate": func() error {
			_, err := resource.CaptureCandidate(t.Context(), sourceless)
			return err
		},
		"candidate of a stored receipt": func() error {
			_, err := resource.CaptureReceipt(t.Context(), orphaned)
			return err
		},
	}
	for name, read := range readers {
		t.Run(name, func(t *testing.T) {
			store.SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
			err := read()
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("absent required record over a failed proof = %v; want uncertain durability alone", err)
			}
			if err = read(); !errors.Is(err, task.ErrEvidenceFault) || !prooferr.AllErrorCauses(err, func(cause error) bool {
				return errors.Is(cause, task.ErrEvidenceFault) || errors.Is(cause, fs.ErrNotExist)
			}) {
				t.Fatalf("absent required record after the proof recovered = %v; want an evidence fault over its absence", err)
			}
		})
	}
}

// A malformed family name in a listing is an evidence fault decided from the
// listing, so it follows the transaction's proof.
func TestMalformedListedNameFollowsItsProof(t *testing.T) {
	cases := map[string]struct {
		name string
		read func(*Resource) error
	}{
		"reservation": {"use-1.json", func(resource *Resource) error {
			_, err := resource.Reservation(t.Context())
			return err
		}},
		"turn baseline": {baselinekey.Prefix + "x.json", func(resource *Resource) error {
			_, err := resource.TurnBaselines(t.Context())
			return err
		}},
		"operation reference": {attachment.Name("x"), func(resource *Resource) error {
			_, err := resource.OperationIDs(t.Context())
			return err
		}},
		"capture record": {captureindex.CandidateName("x"), func(resource *Resource) error {
			_, err := resource.CaptureIDs(t.Context())
			return err
		}},
	}
	for label, testCase := range cases {
		t.Run(label, func(t *testing.T) {
			store, resource, _ := journalfixture.Open(t, EstablishResource)
			defer journalfixture.Close(t, resource)
			seedResourceRecordForTest(t, resource, testCase.name, struct{}{})
			store.SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
			err := testCase.read(resource)
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("malformed listed name over a failed proof = %v; want uncertain durability alone", err)
			}
			if err = testCase.read(resource); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("malformed listed name after the proof recovered = %v; want an evidence fault", err)
			}
		})
	}
}
