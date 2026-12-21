package submission_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

// A valid receipt winner that differs from the candidate is a mismatch only
// once it is proven durable; until then the comparison is uncertain.
func TestSupervisorReceiptMismatchFollowsTheWinnerProof(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	different := submitfixture.Receipt(t, td)
	different.NumericTaskID++
	entries := map[string]func() error{
		"RecordSupervisorReceipt":        func() error { return td.RecordSupervisorReceipt(different) },
		"RecordSupervisorReceiptContext": func() error { return td.RecordSupervisorReceiptContext(t.Context(), different) },
	}
	for label, record := range entries {
		fault := &prooffixture.WinnerFault{}
		s.SetFaultInjector(fault)
		err := record()
		s.SetFaultInjector(nil)
		prooffixture.RequireUnproven(t, label, err, fault)
		if err = record(); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("%s over a proven different winner = %v, want an identity mismatch", label, err)
		}
	}
}

// A receipt that does not match the recorded submission is refused only once
// that submission is proven durable.
func TestSupervisorReceiptSubmissionMismatchFollowsItsProof(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	different := submitfixture.Receipt(t, td)
	different.SpecSHA256 = taskdigest.ComputeSHA256([]byte("another spec"))
	entries := map[string]func() error{
		"RecordSupervisorReceipt":        func() error { return td.RecordSupervisorReceipt(different) },
		"RecordSupervisorReceiptContext": func() error { return td.RecordSupervisorReceiptContext(t.Context(), different) },
	}
	for label, record := range entries {
		fault := &prooffixture.WinnerFault{}
		s.SetFaultInjector(fault)
		err := record()
		s.SetFaultInjector(nil)
		prooffixture.RequireUnproven(t, label, err, fault)
		if err = record(); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("%s over a proven submission = %v, want an identity mismatch", label, err)
		}
	}
}

// A staged recovery records a receipt on a submission an earlier process
// published, so it proves that submission before the receipt follows from it.
func TestRecoveredSupervisorReceiptProvesTheSubmission(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	submit, err := td.ReadSubmission()
	testassert.Must(t, err)
	ref := submit.Supervisor
	receipt := supervisorreceipt.SupervisorReceipt{SchemaVersion: task.SchemaVersion, RootID: submit.RootID, TaskID: submit.TaskID, SpecSHA256: submit.SpecSHA256, MetaSHA256: submit.MetaSHA256, NumericTaskID: 7, Label: submit.Label, ConfigPath: ref.ConfigPath, ConfigDigest: ref.ConfigDigest, Endpoint: ref.Endpoint, ObservedVersion: ref.ObservedVersion, ClientExecutable: ref.ClientExecutable, ClientSHA256: ref.ClientSHA256, ResolvedConfigSHA256: ref.ResolvedConfigSHA256}
	fault := &prooffixture.WinnerFault{}
	s.SetFaultInjector(fault)
	err = td.RecordRecoveredSupervisorReceiptContext(t.Context(), receipt)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Acknowledgements() == 0 {
		t.Fatalf("recovered receipt over an unproven submission = %v after %d acknowledgements; want uncertain durability", err, fault.Acknowledgements())
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "supervisor.ref.json"))
	testassert.Must(t, td.RecordRecoveredSupervisorReceiptContext(t.Context(), receipt))
}

func TestRefusedReceiptSymlinkCannotBeAcknowledged(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	winner := submitfixture.Receipt(t, td)
	path := filepath.Join(td.Dir, "supervisor.ref.json")
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	fault := &prooffixture.WinnerFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	for _, err := range []error{td.RecordSupervisorReceipt(winner), td.RecordSupervisorReceiptContext(t.Context(), winner)} {
		var fact *controlfact.ControlFactError
		if !errors.As(err, &fact) || fact.Name != "supervisor.ref.json" || !errors.Is(err, syscall.ELOOP) || errors.Is(err, prooferr.ErrUncertainDurability) || fault.Acknowledgements() != 0 {
			t.Errorf("refused receipt = %v, proofs = %d", err, fault.Acknowledgements())
		}
	}
	store.SetFaultInjector(nil)
	testassert.Must(t, os.Remove(path))
	testassert.Must(t, os.Rename(path+".original", path))
	testassert.Must(t, td.RecordSupervisorReceipt(winner))
}

// A receipt winner whose bytes cannot be read decided nothing: its read fault
// keeps its resource and cause, and no winner acknowledgement is attempted,
// so a failed acknowledgement cannot replace it.
func TestSupervisorReceiptUnreadableWinnerKeepsItsReadFault(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*taskdir.SubmissionPermit](t, td)
	winner := submitfixture.Receipt(t, td)
	path := filepath.Join(td.Dir, "supervisor.ref.json")
	testassert.Must(t, os.Chmod(path, 0))
	t.Cleanup(func() { testassert.Must(t, os.Chmod(path, 0o600)) })
	entries := map[string]func() error{
		"RecordSupervisorReceipt":        func() error { return td.RecordSupervisorReceipt(winner) },
		"RecordSupervisorReceiptContext": func() error { return td.RecordSupervisorReceiptContext(t.Context(), winner) },
	}
	for label, record := range entries {
		fault := &prooffixture.WinnerFault{}
		s.SetFaultInjector(fault)
		err := record()
		s.SetFaultInjector(nil)
		var fact *controlfact.ControlFactError
		if !errors.As(err, &fact) || fact.Name != "supervisor.ref.json" || !errors.Is(err, fs.ErrPermission) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("%s over an unreadable winner = %v; want its read fault on supervisor.ref.json, not uncertain durability", label, err)
		}
		if fault.Acknowledgements() != 0 {
			t.Fatalf("%s acknowledged a winner it could not read", label)
		}
	}
}
