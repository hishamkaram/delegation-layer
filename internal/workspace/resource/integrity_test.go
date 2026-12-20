package resource

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/captureindex"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitbinding"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/removal"
)

func TestCaptureIDsRejectsMalformedNamesInOwnedRecordFamilies(t *testing.T) {
	cases := []struct {
		name    string
		receipt bool
	}{
		{name: captureindex.CandidateName("not-a-task-id")},
		{name: captureindex.ReceiptName("not-a-task-id"), receipt: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, resource, _ := journalfixture.Open(t, EstablishResource)
			defer journalfixture.Close(t, resource)
			if err := resource.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				if testCase.receipt {
					_, err := tx.Put(testCase.name, capturecontract.CaptureReceipt{})
					return err
				}
				_, err := tx.Put(testCase.name, capturecontract.CaptureCandidate{})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := resource.CaptureIDs(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("malformed capture name error=%v, want evidence fault", err)
			}
		})
	}
}

func TestResourceRegistrationUsesAuthoritativeSource(t *testing.T) {
	t.Run("missing source", func(t *testing.T) {
		_, resource, _ := journalfixture.Open(t, EstablishResource)
		defer journalfixture.Close(t, resource)
		source := gitfixture.Source(t)
		registration := resourceRegistrationForTest(resource, source)
		seedRegistrationForTest(t, resource, registration)
		if _, err := resource.Registration(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("missing source read error=%v, want evidence fault", err)
		}
		if err := resource.RecordRegistration(t.Context(), registration); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("missing source write error=%v, want evidence fault", err)
		}
	})

	t.Run("mismatching source", func(t *testing.T) {
		_, resource, _ := journalfixture.Open(t, EstablishResource)
		defer journalfixture.Close(t, resource)
		source := gitfixture.Source(t)
		if err := resource.RecordSource(t.Context(), source); err != nil {
			t.Fatal(err)
		}
		registration := resourceRegistrationForTest(resource, source)
		registration.BaseOID = strings.Repeat("b", 40)
		if err := resource.RecordRegistration(t.Context(), registration); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("mismatching source write error=%v, want evidence fault", err)
		}
		seedRegistrationForTest(t, resource, registration)
		if _, err := resource.Registration(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("mismatching source read error=%v, want evidence fault", err)
		}
	})

	t.Run("corrupt source", testResourceRegistrationCorruptSource)
}

func testResourceRegistrationCorruptSource(t *testing.T) {
	t.Helper()
	store, resource, request := journalfixture.Open(t, EstablishResource)
	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	registration := resourceRegistrationForTest(resource, source)
	if err := resource.RecordRegistration(t.Context(), registration); err != nil {
		t.Fatal(err)
	}
	journalfixture.Close(t, resource)
	if err := os.WriteFile(filepath.Join(store.Root, "workspaces", request.WorkspaceID, gitbinding.SourceName), []byte("{not-json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := LoadResource(t.Context(), store, request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	defer journalfixture.Close(t, reopened)
	if _, err = reopened.Registration(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("corrupt source read error=%v, want evidence fault", err)
	}
	if err = reopened.RecordRegistration(t.Context(), registration); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("corrupt source write error=%v, want evidence fault", err)
	}
}

func TestTerminalReadersRequireAuthoritativeOperationIdentity(t *testing.T) {
	t.Run("removed", func(t *testing.T) {
		_, resource, _ := journalfixture.Open(t, EstablishResource)
		defer journalfixture.Close(t, resource)
		release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('b')}
		if err := resource.RecordRelease(t.Context(), release); err != nil {
			t.Fatal(err)
		}
		mismatched := releasecontract.RemovedRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('c')}
		seedRemovedForTest(t, resource, mismatched)
		if _, err := resource.Removed(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("mismatching removed read error=%v, want evidence fault", err)
		}
		if err := resource.RecordRemoved(t.Context(), release.OperationID); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("mismatching removed replay error=%v, want evidence fault", err)
		}
	})

	t.Run("forgotten", func(t *testing.T) {
		_, resource, _ := journalfixture.Open(t, EstablishResource)
		defer journalfixture.Close(t, resource)
		intent := forgetcontract.ForgetIntent{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('d'), BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)}
		if err := resource.RecordForgetIntent(t.Context(), intent); err != nil {
			t.Fatal(err)
		}
		mismatched := forgetcontract.ForgottenRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: journaltest.ID('e')}
		seedForgottenForTest(t, resource, mismatched)
		if _, err := resource.Forgotten(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("mismatching forgotten read error=%v, want evidence fault", err)
		}
		if err := resource.RecordForgotten(t.Context(), intent.OperationID); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("mismatching forgotten replay error=%v, want evidence fault", err)
		}
	})
}

func resourceRegistrationForTest(resource *Resource, source gitrepocontract.Source) registrationcontract.Registration {
	checkoutPath := filepath.Join(resource.Request().Container, resource.Request().WorkspaceID, "checkout")
	return registrationcontract.Registration{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID,
		SourceRoot: source.Root, CommonDir: source.CommonDir, GitDir: source.GitDir,
		AdminDir: filepath.Join(checkoutPath, ".git"), AdminBacklink: filepath.Join(checkoutPath, ".git"),
		CheckoutPath: checkoutPath, CanonicalCwd: checkoutPath, RelativeCwd: source.RelativeCwd,
		BaseOID: source.BaseOID, ObjectFormat: source.ObjectFormat, BaseRef: "HEAD",
		ContainerIdentity: locationcontract.DirectoryIdentity{Device: 1, Inode: 2}, CheckoutIdentity: locationcontract.DirectoryIdentity{Device: 3, Inode: 4},
	}
}

func seedRegistrationForTest(t *testing.T, resource *Resource, registration registrationcontract.Registration) {
	t.Helper()
	if err := resource.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put(gitbinding.RegistrationName, registration)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func seedRemovedForTest(t *testing.T, resource *Resource, record releasecontract.RemovedRecord) {
	t.Helper()
	if err := resource.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put(removal.ReceiptName, record)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func seedForgottenForTest(t *testing.T, resource *Resource, record forgetcontract.ForgottenRecord) {
	t.Helper()
	if err := resource.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put(forget.ReceiptName, record)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
