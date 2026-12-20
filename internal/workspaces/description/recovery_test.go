package description_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspaceoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	workspaceresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	capturefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/forgetfixture"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func recoveryRegistration(f *recoveryfixture.RecoveryFixture, source gitrepocontract.Source) registrationcontract.Registration {
	checkout := filepath.Join(f.Resource.Request().Container, f.Resource.Request().WorkspaceID, "checkout")
	return registrationcontract.Registration{
		SchemaVersion: task.SchemaVersion, WorkspaceID: f.Resource.Request().WorkspaceID,
		SourceRoot: source.Root, CommonDir: source.CommonDir, GitDir: source.GitDir,
		AdminDir: filepath.Join(checkout, ".git"), AdminBacklink: filepath.Join(checkout, ".git"),
		CheckoutPath: checkout, CanonicalCwd: checkout, RelativeCwd: source.RelativeCwd,
		BaseOID: source.BaseOID, ObjectFormat: source.ObjectFormat,
		ContainerIdentity: locationcontract.DirectoryIdentity{Device: 1, Inode: 2},
		CheckoutIdentity:  locationcontract.DirectoryIdentity{Device: 1, Inode: 3},
	}
}

func seedWorkspaceRegistration(t *testing.T, store *taskdir.Store, workspaceID string, record registrationcontract.Registration) {
	t.Helper()
	control, err := store.OpenWorkspace(t.Context(), workspaceID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var created bool
	if err = control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		var putErr error
		created, putErr = tx.Put("registration.json", record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("registration seed did not create a durable winner")
	}
}

func seedWorkspaceRemoved(t *testing.T, store *taskdir.Store, workspaceID string, record releasecontract.RemovedRecord) {
	t.Helper()
	control, err := store.OpenWorkspace(t.Context(), workspaceID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var created bool
	if err = control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		var putErr error
		created, putErr = tx.Put("removed.json", record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("removed seed did not create a durable winner")
	}
}

func seedWorkspaceForgotten(t *testing.T, store *taskdir.Store, workspaceID string, record forgetcontract.ForgottenRecord) {
	t.Helper()
	control, err := store.OpenWorkspace(t.Context(), workspaceID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	var created bool
	if err = control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		var putErr error
		created, putErr = tx.Put("forgotten.json", record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("forgotten seed did not create a durable winner")
	}
}

func prepareRegistrationRecovery(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name string) {
	t.Helper()
	source := recoveryfixture.RecoverySource(fixture)
	if err := fixture.Resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	registration := recoveryRegistration(fixture, source)
	switch name {
	case "matching":
		if err := fixture.Resource.RecordRegistration(t.Context(), registration); err != nil {
			t.Fatal(err)
		}
		fixture.Restart(t)
	case "conflicting":
		conflict := registration
		conflict.BaseOID = strings.Repeat("b", 40)
		seedWorkspaceRegistration(t, fixture.Store, fixture.Resource.Request().WorkspaceID, conflict)
		fixture.Restart(t)
	case "unreadable":
		if err := fixture.Resource.RecordRegistration(t.Context(), registration); err != nil {
			t.Fatal(err)
		}
		fixture.CorruptResourceRecord(t, "registration.json")
	}
}

func requireEvidenceFault(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("%s=%v, want evidence fault", label, err)
	}
}

func assertWorkspaceState(t *testing.T, response workspacedescription.Description, err error, wantState string, wantError bool) {
	t.Helper()
	if wantError {
		requireEvidenceFault(t, "description error", err)
		return
	}
	if err != nil || response.State != wantState {
		t.Fatalf("description=%+v err=%v, want state %q", response, err, wantState)
	}
}

func TestWorkspaceRegistrationRecoveryClassifiesRecordStates(t *testing.T) {
	cases := []struct {
		name      string
		wantState string
		wantError bool
	}{
		{name: "absent", wantState: "provisioning"},
		{name: "matching", wantState: "retained"},
		{name: "conflicting", wantError: true},
		{name: "unreadable", wantError: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			prepareRegistrationRecovery(t, fixture, testCase.name)
			response, err := workspacedescription.Describe(t.Context(), fixture.Resource)
			assertWorkspaceState(t, response, err, testCase.wantState, testCase.wantError)
		})
	}
}

func recordCaptureAndClose(t *testing.T, fixture *recoveryfixture.RecoveryFixture, reservation usecontract.Reservation, receipt capturecontract.CaptureReceipt) {
	t.Helper()
	if err := fixture.Resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Resource.CloseReservation(t.Context(), reservation, receipt.Status, receipt.OperationID); err != nil {
		t.Fatal(err)
	}
}

func prepareCaptureReceiptRecovery(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name string) (usecontract.Reservation, capturecontract.CaptureReceipt) {
	t.Helper()
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.Resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: strings.Repeat("d", 32),
		Subject: subject, Status: "unavailable", ReasonCode: "capture_failed",
		TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination proof")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("worker wait proof")),
	}
	switch name {
	case "absent":
		fixture.Restart(t)
	case "matching", "conflicting":
		recordCaptureAndClose(t, fixture, reservation, receipt)
		fixture.Restart(t)
	case "unreadable":
		recordCaptureAndClose(t, fixture, reservation, receipt)
		fixture.CorruptResourceRecord(t, "capture-receipt-"+receipt.OperationID+".json")
	}
	return reservation, receipt
}

func settleCaptureReceiptRecovery(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name string, reservation usecontract.Reservation, receipt capturecontract.CaptureReceipt) {
	t.Helper()
	switch name {
	case "absent":
		busy, busyErr := workspacedescription.Describe(t.Context(), fixture.Resource)
		if busyErr != nil || busy.State != "busy" || busy.NextAction != "watch_workspace" {
			t.Fatalf("unpublished capture obligation description=%+v err=%v", busy, busyErr)
		}
		recordCaptureAndClose(t, fixture, reservation, receipt)
	case "matching":
		recordCaptureAndClose(t, fixture, reservation, receipt)
	case "conflicting":
		conflict := receipt
		conflict.ReasonCode = "different_capture"
		requireEvidenceFault(t, "conflicting receipt write", fixture.Resource.RecordCaptureReceipt(t.Context(), conflict))
	case "unreadable":
		requireEvidenceFault(t, "unreadable receipt replay", fixture.Resource.RecordCaptureReceipt(t.Context(), receipt))
	}
}

func assertCaptureDescription(t *testing.T, response workspacedescription.Description, err error, receipt capturecontract.CaptureReceipt, wantError bool) {
	t.Helper()
	if wantError {
		requireEvidenceFault(t, "description error", err)
		return
	}
	if err != nil || response.Capture == nil || response.Capture.OperationID != receipt.OperationID || response.Capture.Status != receipt.Status {
		t.Fatalf("capture description=%+v err=%v", response, err)
	}
}

func TestWorkspaceCaptureReceiptRecoveryClassifiesRecordStates(t *testing.T) {
	cases := []struct {
		name      string
		wantError bool
	}{
		{name: "absent"},
		{name: "matching"},
		{name: "conflicting"},
		{name: "unreadable", wantError: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			reservation, receipt := prepareCaptureReceiptRecovery(t, fixture, testCase.name)
			settleCaptureReceiptRecovery(t, fixture, testCase.name, reservation, receipt)
			response, err := workspacedescription.Describe(t.Context(), fixture.Resource)
			assertCaptureDescription(t, response, err, receipt, testCase.wantError)
		})
	}
}

func prepareOperationResultRecovery(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name string) (string, workspace.OperationResult) {
	t.Helper()
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	operationID := strings.Repeat("e", 32)
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, operationID, workspace.OperationCapture, subject)
	operationlife.SeedRealOperationClosure(t, fixture.Store, operation, workspaceclosure.OperationClosed)
	failure := workspace.OperationResult{
		SchemaVersion: task.SchemaVersion, OperationID: operationID, RequestSHA256: operation.Digest(),
		Status: "failed", ReasonCode: "capture_failed",
	}
	success := capturefixture.SuccessfulCaptureResult(operation)
	switch name {
	case "matching", "unreadable":
		if err := operation.RecordResult(t.Context(), success); err != nil {
			t.Fatal(err)
		}
	case "conflicting":
		if err := operation.RecordResult(t.Context(), failure); err != nil {
			t.Fatal(err)
		}
	case "absent":
	}
	if err := operation.Close(); err != nil {
		t.Fatal(err)
	}
	switch name {
	case "unreadable":
		fixture.CorruptOperationRecord(t, operationID, "result.json")
	default:
		fixture.Restart(t)
	}
	return operationID, success
}

func replayOperationResult(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name, operationID string, success workspace.OperationResult) {
	t.Helper()
	loaded, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, operationID)
	if err != nil {
		t.Fatal(err)
	}
	switch name {
	case "matching":
		if err = loaded.RecordResult(t.Context(), success); err != nil {
			t.Fatalf("matching result replay=%v", err)
		}
	case "conflicting":
		requireEvidenceFault(t, "conflicting result replay", loaded.RecordResult(t.Context(), success))
	case "unreadable":
		requireEvidenceFault(t, "unreadable result replay", loaded.RecordResult(t.Context(), success))
	case "absent":
	}
	if err = loaded.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertOperationDescription(t *testing.T, name string, response workspacedescription.Description, err error) {
	t.Helper()
	switch name {
	case "absent":
		if !errors.Is(err, workspaceresult.ErrOperationResultUnavailable) || response.NextAction == "watch_workspace" || response.ReasonCode != "operation_result_unavailable" {
			t.Fatalf("closed worker with missing result err=%v response=%+v, want unavailable", err, response)
		}
	case "matching":
		if err != nil || response.Operation == nil || response.Operation.Status != "succeeded" {
			t.Fatalf("matching operation description=%+v err=%v", response, err)
		}
	case "conflicting":
		if err == nil || response.Operation == nil || response.Operation.Status != "failed" || response.Operation.ReasonCode != "capture_failed" {
			t.Fatalf("conflicting operation description err=%v response=%+v, want retained failed winner", err, response)
		}
	case "unreadable":
		requireEvidenceFault(t, "unreadable operation description", err)
	}
}

func TestWorkspaceOperationResultRecoveryClassifiesRecordStates(t *testing.T) {
	cases := []struct {
		name string
	}{
		{name: "absent"},
		{name: "matching"},
		{name: "conflicting"},
		{name: "unreadable"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			operationID, success := prepareOperationResultRecovery(t, fixture, testCase.name)
			replayOperationResult(t, fixture, testCase.name, operationID, success)
			response := workspacedescription.Description{}
			err := workspaceoutcome.DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &response)
			assertOperationDescription(t, testCase.name, response, err)
		})
	}
}

func recordRemoved(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) {
	t.Helper()
	if err := fixture.Resource.RecordRemoved(t.Context(), operationID); err != nil {
		t.Fatal(err)
	}
}

func prepareReleaseRecovery(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name string) {
	t.Helper()
	releaseID := strings.Repeat("e", 32)
	release := releasecontract.ReleaseRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: releaseID}
	if err := fixture.Resource.RecordRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	removed := releasecontract.RemovedRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: releaseID}
	switch name {
	case "matching":
		recordRemoved(t, fixture, releaseID)
		fixture.Restart(t)
		recordRemoved(t, fixture, releaseID)
	case "conflicting":
		removed.OperationID = strings.Repeat("f", 32)
		seedWorkspaceRemoved(t, fixture.Store, fixture.Resource.Request().WorkspaceID, removed)
		fixture.Restart(t)
		requireEvidenceFault(t, "conflicting removed replay", fixture.Resource.RecordRemoved(t.Context(), releaseID))
	case "unreadable":
		recordRemoved(t, fixture, releaseID)
		fixture.CorruptResourceRecord(t, "removed.json")
	case "absent":
		fixture.Restart(t)
	}
}

func assertReleaseDescription(t *testing.T, name string, response workspacedescription.Description, err error, wantState string, wantError bool) {
	t.Helper()
	assertWorkspaceState(t, response, err, wantState, wantError)
	if !wantError && name == "absent" && response.NextAction != "retry_release" {
		t.Fatalf("absent cleanup next action=%q, want retry_release", response.NextAction)
	}
}

func TestWorkspaceReleaseRecoveryClassifiesCleanupReceiptStates(t *testing.T) {
	cases := []struct {
		name      string
		wantState string
		wantError bool
	}{
		{name: "absent", wantState: "cleanup_pending"},
		{name: "matching", wantState: "released"},
		{name: "conflicting", wantError: true},
		{name: "unreadable", wantError: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			prepareReleaseRecovery(t, fixture, testCase.name)
			response, err := workspacedescription.Describe(t.Context(), fixture.Resource)
			assertReleaseDescription(t, testCase.name, response, err, testCase.wantState, testCase.wantError)
		})
	}
}

func recordForgotten(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) {
	t.Helper()
	if err := fixture.Resource.RecordForgotten(t.Context(), operationID); err != nil {
		t.Fatal(err)
	}
}

func prepareForgetRecovery(t *testing.T, fixture *recoveryfixture.RecoveryFixture, name string) {
	t.Helper()
	forgetID := forgetfixture.Prepare(t, fixture)
	forgotten := forgetcontract.ForgottenRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID, OperationID: forgetID}
	switch name {
	case "matching":
		recordForgotten(t, fixture, forgetID)
		fixture.Restart(t)
		recordForgotten(t, fixture, forgetID)
	case "conflicting":
		forgotten.OperationID = strings.Repeat("a", 32)
		seedWorkspaceForgotten(t, fixture.Store, fixture.Resource.Request().WorkspaceID, forgotten)
		fixture.Restart(t)
		requireEvidenceFault(t, "conflicting forgotten replay", fixture.Resource.RecordForgotten(t.Context(), forgetID))
	case "unreadable":
		recordForgotten(t, fixture, forgetID)
		fixture.CorruptResourceRecord(t, "forgotten.json")
	case "absent":
		fixture.Restart(t)
	}
}

func assertForgetDescription(t *testing.T, response workspacedescription.Description, err error, wantState, wantEvidence string, wantError bool) {
	t.Helper()
	if wantError {
		requireEvidenceFault(t, "description error", err)
		return
	}
	if err != nil || response.State != wantState || response.EvidenceState != wantEvidence {
		t.Fatalf("description=%+v err=%v, want state/evidence %q/%q", response, err, wantState, wantEvidence)
	}
}

func TestWorkspaceForgetRecoveryClassifiesTombstoneStates(t *testing.T) {
	cases := []struct {
		name         string
		wantState    string
		wantEvidence string
		wantError    bool
	}{
		{name: "absent", wantState: "forgetting", wantEvidence: "forgetting"},
		{name: "matching", wantState: "forgotten", wantEvidence: "forgotten"},
		{name: "conflicting", wantError: true},
		{name: "unreadable", wantError: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			prepareForgetRecovery(t, fixture, testCase.name)
			response, err := workspacedescription.Describe(t.Context(), fixture.Resource)
			assertForgetDescription(t, response, err, testCase.wantState, testCase.wantEvidence, testCase.wantError)
		})
	}
}
