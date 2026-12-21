package taskdir

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func savedConnectorSelection(t *testing.T, store *Store, id string) (connectorselect.TaskSelection, connectorselect.Receipt) {
	t.Helper()
	identity, err := store.RecordedTaskIdentityContext(t.Context(), id)
	testassert.Must(t, err)
	receipt, err := identity.ConnectorReceipt()
	testassert.Must(t, err)
	digest := sha256.Sum256([]byte(receipt.ProjectToken))
	return connectorselect.TaskSelection{
		RootToken: receipt.RootToken, ProjectSHA256: fmt.Sprintf("%x", digest),
		Origin: receipt.Origin.Clone(), SpecSHA256: receipt.SpecSHA256,
		WorkspaceConstraint: receipt.WorkspaceConstraint.Clone(),
	}, *receipt
}

func TestConnectorTaskSelectionSurvivesRemovedProject(t *testing.T) {
	store, td, _, workspace := workspacePreparedTask(t)
	selection, receipt := savedConnectorSelection(t, store, td.TaskID)
	before, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	testassert.Must(t, err)
	testassert.Must(t, os.RemoveAll(workspace))
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	guard, err := reader.BorrowConnectorTaskControlContext(t.Context(), td.TaskID, selection)
	testassert.Must(t, err)
	testassert.Must(t, guard.Validate(t.Context()))
	observed, err := reader.ReadConnectorReceiptContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if !reflect.DeepEqual(receipt, *observed) {
		t.Fatal("removed project changed canonical receipt")
	}
	legacy := selection
	legacy.ProjectSHA256, legacy.ProjectToken = "", receipt.ProjectToken
	guard, err = store.BorrowConnectorTaskControlContext(t.Context(), td.TaskID, legacy)
	testassert.Must(t, err)
	testassert.Must(t, guard.Validate(t.Context()))
	after, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	testassert.Must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("historical guard rewrote saved task request")
	}
	if _, err = store.RequireConnectorContext(t.Context(), selection.RootToken, selection.ProjectSHA256, workspace); err == nil {
		t.Fatal("historical hash became new admission authority")
	}
}

func TestConnectorTaskSelectionRejectsIncorrectCanonicalGuardsWithoutMutation(t *testing.T) {
	store, td, _, workspace := workspacePreparedTask(t)
	selection, receipt := savedConnectorSelection(t, store, td.TaskID)
	testassert.Must(t, os.RemoveAll(workspace))
	decoded, err := base64.RawURLEncoding.DecodeString(receipt.ProjectToken)
	testassert.Must(t, err)
	changes := []struct {
		name string
		edit func(*connectorselect.TaskSelection)
	}{
		{"root", func(s *connectorselect.TaskSelection) { s.RootToken = strings.Repeat("0", 64) }},
		{"project", func(s *connectorselect.TaskSelection) { s.ProjectSHA256 = strings.Repeat("0", 64) }},
		{"decoded token hash", func(s *connectorselect.TaskSelection) { s.ProjectSHA256 = fmt.Sprintf("%x", sha256.Sum256(decoded)) }},
		{"origin", func(s *connectorselect.TaskSelection) { s.Origin.OperationID = "other-operation" }},
		{"spec", func(s *connectorselect.TaskSelection) { s.SpecSHA256 = strings.Repeat("0", 64) }},
		{"workspace", func(s *connectorselect.TaskSelection) { s.WorkspaceConstraint.RelativeProject = "other-project" }},
	}
	before := testfiles.Snapshot(t, store.Root)
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			candidate := selection
			candidate.Origin = selection.Origin.Clone()
			candidate.WorkspaceConstraint = selection.WorkspaceConstraint.Clone()
			change.edit(&candidate)
			_, err := store.BorrowConnectorTaskControlContext(t.Context(), td.TaskID, candidate)
			if !errors.Is(err, task.ErrRequestConflict) && !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("incorrect %s guard: %v", change.name, err)
			}
			if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
				t.Fatal("rejected selection mutated task store")
			}
		})
	}
}

func TestConnectorTaskSelectionRejectsInvalidBoundaryValues(t *testing.T) {
	store, td, _, _ := workspacePreparedTask(t)
	selection, receipt := savedConnectorSelection(t, store, td.TaskID)
	changes := []struct {
		name string
		edit func(*connectorselect.TaskSelection)
	}{
		{"no project", func(s *connectorselect.TaskSelection) { s.ProjectSHA256 = "" }},
		{"both project forms", func(s *connectorselect.TaskSelection) { s.ProjectToken = receipt.ProjectToken }},
		{"uppercase hash", func(s *connectorselect.TaskSelection) { s.ProjectSHA256 = strings.Repeat("A", 64) }},
		{"invalid token", func(s *connectorselect.TaskSelection) { s.ProjectSHA256, s.ProjectToken = "", "invalid" }},
		{"missing origin", func(s *connectorselect.TaskSelection) { s.Origin = nil }},
		{"invalid origin", func(s *connectorselect.TaskSelection) { s.Origin.OperationID = "invalid operation" }},
		{"invalid root", func(s *connectorselect.TaskSelection) { s.RootToken = "invalid" }},
		{"invalid spec", func(s *connectorselect.TaskSelection) { s.SpecSHA256 = "invalid" }},
	}
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			candidate := selection
			candidate.Origin = selection.Origin.Clone()
			change.edit(&candidate)
			if err := candidate.Validate(); err == nil {
				t.Fatal("invalid selection passed boundary validation")
			}
			if err := candidate.MatchReceipt(receipt); err == nil {
				t.Fatal("invalid selection matched saved receipt")
			}
		})
	}
}

// The successful selection is still input to the action's later proof.
// Only an early refusal that actually used saved bytes proves them here.
func TestConnectorMutationProvesOnlySavedSelectionRefusal(t *testing.T) {
	store, td, _, _ := workspacePreparedTask(t)
	selection, receipt := savedConnectorSelection(t, store, td.TaskID)
	failure := errors.New("task selection proof failed")
	store.SetFaultInjector(&fenceProofFailure{directory: td.Dir, failure: failure})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	guard, frozen, err := store.BorrowConnectorTaskMutationContext(t.Context(), td.TaskID, selection)
	testassert.Must(t, err)
	testassert.Must(t, guard.Validate(t.Context()))
	if frozen == nil || taskdigest.ComputeSHA256(frozen.data) != receipt.SpecSHA256 {
		t.Fatal("mutation guard did not retain the selected request")
	}
	badRoot := selection
	badRoot.RootToken = strings.Repeat("0", 64)
	_, _, err = store.BorrowConnectorTaskMutationContext(t.Context(), td.TaskID, badRoot)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("independent root refusal: %v", err)
	}
	selection.SpecSHA256 = strings.Repeat("0", 64)
	_, err = store.BorrowConnectorTaskControlContext(t.Context(), td.TaskID, selection)
	if !errors.Is(err, task.ErrRequestConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("passive comparison: %v", err)
	}
	guard, frozen, err = store.BorrowConnectorTaskMutationContext(t.Context(), td.TaskID, selection)
	if guard != nil || frozen != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, failure) || errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("unproven comparison: guard=%t identity=%t err=%v", guard != nil, frozen != nil, err)
	}
}

func TestConnectorHashControlGuardPreservesRootCustodyForAbsentTask(t *testing.T) {
	store, td, _, workspace := workspacePreparedTask(t)
	selection, _ := savedConnectorSelection(t, store, td.TaskID)
	testassert.Must(t, os.RemoveAll(workspace))
	guard, err := store.BorrowConnectorControlSelectionContext(t.Context(), selection.RootToken, "", selection.ProjectSHA256)
	testassert.Must(t, err)
	testassert.Must(t, guard.Validate(t.Context()))
	_, err = store.BorrowConnectorTaskControlContext(t.Context(), strings.Repeat("f", 32), selection)
	if !task.RecordAbsent(err) {
		t.Fatalf("missing canonical request was not absent: %v", err)
	}
	projectfixture.Replace(t, store.Root)
	if err = guard.Validate(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("hash control guard ignored root replacement: %v", err)
	}
}
