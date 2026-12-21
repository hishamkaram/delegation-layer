package reconcile_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcile/rootpin"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/repairfixture"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	gatewayfailure "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcilefailure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
)

type reconciliationGate struct {
	calls       int
	cancel      context.CancelFunc
	beforeApply func()
}

type reconciliationCleanupError struct{ cause error }

func (e *reconciliationCleanupError) Error() string               { return "reconciliation cleanup fixture fault" }
func (e *reconciliationCleanupError) Unwrap() error               { return e.cause }
func (*reconciliationCleanupError) RetainedStore() *taskdir.Store { return nil }

func (g *reconciliationGate) WithQuiescentRoot(ctx context.Context, _ taskdir.RootPin, apply func(context.Context) error) error {
	g.calls++
	if g.cancel != nil {
		g.cancel()
		return ctx.Err()
	}
	if g.beforeApply != nil {
		g.beforeApply()
	}
	return apply(ctx)
}

func runReconciliation(t *testing.T, root string, a input.Arguments, deps gatewayoptions.Dependencies) (gatewayreply.Response, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := gatewaycommand.Run(testcontext.Bounded(t), a, root, true, &stdout, &stderr, deps)
	var result gatewayreply.Response
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("exit=%d output=%s diagnostic=%s: %v", code, &stdout, &stderr, err)
	}
	return result, code
}

func preparedReconciliation(t *testing.T, root string, deps gatewayoptions.Dependencies) gatewayreply.Response {
	t.Helper()
	prepared, code := runReconciliation(t, root, input.Arguments{Action: "repair-context"}, deps)
	if code != 0 || prepared.RootContext == nil || prepared.RootContext.Origin.Device == prepared.RootContext.Accepted.Device || prepared.RootContext.AlreadyReconciled || prepared.NextAction != "confirm_root_context_reconciliation" {
		t.Fatalf("prepare: exit%d %+v", code, prepared)
	}
	return prepared
}

// A committed binding needs doctor, never another confirmation
// (docs/cli-reference.md, root context repair).
func committedReconciliation(t *testing.T, root string, deps gatewayoptions.Dependencies) gatewayreply.Response {
	t.Helper()
	repeated, code := runReconciliation(t, root, input.Arguments{Action: "repair-context"}, deps)
	if code != 0 || repeated.RootContext == nil || !repeated.RootContext.AlreadyReconciled || repeated.NextAction != "run_gateway_doctor" {
		t.Fatalf("prepare after commit: exit%d %+v", code, repeated)
	}
	return repeated
}

func TestGatewayRootContextPrepareIsPassive(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	path := filepath.Join(root, "root.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	preparedReconciliation(t, root, deps)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("prepare changed root: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, ".supervisor", "bootstrap.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepare provisioned supervisor: %v", err)
	}
}

func TestGatewayRootContextConfirmationRequiresInactiveAttestedProfile(t *testing.T) {
	root, client, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	a := input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge}
	gate := &reconciliationGate{}
	deps.RootContextGate = gate
	refused, code := runReconciliation(t, root, a, deps)
	if code == 0 || refused.Failure != "root_cutover_required" || gate.calls != 0 {
		t.Fatalf("confirmation bypassed attestation: exit%d %+v gate%d", code, refused, gate.calls)
	}
	a.OfflineConfirmed = true
	client.Inactive = false
	refused, code = runReconciliation(t, root, a, deps)
	if code != 3 || refused.Failure != "root_context_runtime_active" || gate.calls != 0 {
		t.Fatalf("active connector bypassed: exit%d %+v", code, refused)
	}
}

func TestGatewayRootContextPrepareAndConfirmedRepair(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	a := input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}
	gate := &reconciliationGate{}
	deps.RootContextGate = gate
	confirmed, code := runReconciliation(t, root, a, deps)
	if code != 0 || confirmed.RootContext == nil || gate.calls != 1 || confirmed.NextAction != "run_gateway_doctor" {
		t.Fatalf("confirm: exit%d %+v gate%d", code, confirmed, gate.calls)
	}
	profile := deps.Selected(filepath.Join(root, "gateway"))
	if _, err := profile.Inspect(t.Context()); err != nil {
		t.Fatalf("saved token still rejected: %v", err)
	}
	savedProfile, err := os.ReadFile(filepath.Join(root, "gateway", "profile.json"))
	if err != nil || string(savedProfile) != "retained-profile-and-credential\n" {
		t.Fatalf("profile rewritten: %v", err)
	}
	repeated, code := runReconciliation(t, root, a, deps)
	if code != 0 || repeated.RootContext == nil || !repeated.RootContext.AlreadyReconciled {
		t.Fatalf("idempotent confirm: exit%d %+v", code, repeated)
	}
}

func TestGatewayRootContextBindingOwnsOriginAfterRepair(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	deps.RootContextGate = &reconciliationGate{}
	_, code := runReconciliation(t, root, input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}, deps)
	if code != 0 {
		t.Fatalf("first repair exit%d", code)
	}
	if err := os.WriteFile(filepath.Join(root, "infrastructure", "intent-00000000000000000001.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repeated := committedReconciliation(t, root, deps)
	if repeated.RootContext.Origin != prepared.RootContext.Origin {
		t.Fatalf("binding lost original preimage: %+v", repeated.RootContext)
	}
	replayed, code := runReconciliation(t, root, input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}, deps)
	if code != 0 || replayed.RootContext == nil || !replayed.RootContext.AlreadyReconciled {
		t.Fatalf("replay required old startup history: exit%d %+v", code, replayed)
	}
}

func TestGatewayRootContextConfirmsWithProvenStartupHistory(t *testing.T) {
	for _, name := range []string{"intent-00000000000000000001.json", ".operation.lock"} {
		t.Run(name, func(t *testing.T) {
			testMissingStartupEvidence(t, name)
		})
	}
}

func testMissingStartupEvidence(t *testing.T, name string) {
	t.Helper()
	root, _, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	path := filepath.Join(root, "infrastructure", name)
	held := filepath.Join(t.TempDir(), name)
	old, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	deps.RootContextGate = &reconciliationGate{beforeApply: func() {
		if moveErr := os.Rename(path, held); moveErr != nil {
			t.Fatal(moveErr)
		}
	}}
	args := input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}
	result, code := runReconciliation(t, root, args, deps)
	failure := "root_context_history_unavailable"
	if name == ".operation.lock" {
		failure = "root_context_evidence_unreadable"
	}
	if code != 1 || result.RootContext != nil || result.Failure != failure || result.NextAction != "stop_and_report" {
		t.Fatalf("missing %s at confirmation: exit%d %+v", name, code, result)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing %s was initialized: %v", name, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "root.json")); err != nil || !bytes.Equal(got, old) {
		t.Fatalf("missing %s changed root: %v", name, err)
	}
	if err := os.Rename(held, path); err != nil {
		t.Fatal(err)
	}
	deps.RootContextGate = &reconciliationGate{}
	retry, code := runReconciliation(t, root, args, deps)
	if code != 0 || retry.RootContext == nil || retry.RootContext.AlreadyReconciled {
		t.Fatalf("retry after restoring %s: exit%d %+v", name, code, retry)
	}
}

func TestGatewayRootContextDoesNotExposeWireGuard(t *testing.T) {
	root, client, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	data, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"token_sha256", client.Local.DelegateRootContext, taskdigest.ComputeSHA256([]byte(client.Local.DelegateRootContext))} {
		if strings.Contains(string(data), private) {
			t.Fatal("root repair response exposes a raw token or wire guard")
		}
	}
}

func TestGatewayRootContextRuntimeErrorsRetainWholeCause(t *testing.T) {
	// The caller's context ended, so pure interruption leaves are its own.
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, test := range []struct {
		cause         error
		code          int
		failure, next string
	}{
		{supervisormaintenance.ErrRuntimeQuiescenceBusy, 3, "root_context_native_work_pending", "wait_for_native_work"},
		{os.ErrPermission, 1, "root_context_evidence_unreadable", "stop_and_report"},
		{context.Canceled, 1, "gateway_operation_interrupted", "inspect_same_profile"},
		{context.DeadlineExceeded, 1, "gateway_operation_interrupted", "inspect_same_profile"},
		{errors.Join(context.Canceled, context.DeadlineExceeded), 1, "gateway_operation_interrupted", "inspect_same_profile"},
		{errors.Join(context.Canceled, os.ErrPermission), 1, "root_context_evidence_unreadable", "stop_and_report"},
		{&reconciliationCleanupError{cause: context.Canceled}, 1, "root_context_evidence_unreadable", "stop_and_report"},
		{errors.Join(supervisormaintenance.ErrRuntimeQuiescenceBusy, os.ErrPermission), 1, "root_context_evidence_unreadable", "stop_and_report"},
		{&reconciliationCleanupError{cause: supervisormaintenance.ErrRuntimeQuiescenceBusy}, 1, "root_context_evidence_unreadable", "stop_and_report"},
	} {
		classified := reconcilefailure.Native(ended, test.cause)
		if !errors.Is(classified, test.cause) {
			t.Fatal("runtime classification lost its cause")
		}
		failure, next, code := gatewayfailure.Project(classified)
		if code != test.code || failure != test.failure || next != test.next {
			t.Fatalf("runtime error %v: code%d failure%s next%s", test.cause, code, failure, next)
		}
	}
}

// Regression (#212): a quiescence scan that saw clean busy work and then
// ended was reported as unreadable evidence. Like the supervisor owner, only
// the observation's own ended context makes it an interruption.
func TestGatewayRootContextRuntimeBusyThenInterrupted(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	busy := &supervisormaintenance.RuntimeMaintenanceError{Kind: "task", ID: "busy", Cause: supervisormaintenance.ErrRuntimeQuiescenceBusy}
	closeFault := errors.New("fixture client close fault")
	for _, test := range []struct {
		name          string
		ctx           context.Context
		cause         error
		closeErr      error
		code          int
		failure, next string
	}{
		{"canceled after busy", ended, errors.Join(context.Canceled, busy), nil, 1, "gateway_operation_interrupted", "inspect_same_profile"},
		{"deadline after busy", ended, errors.Join(context.DeadlineExceeded, supervisormaintenance.ErrRuntimeQuiescenceBusy), nil, 1, "gateway_operation_interrupted", "inspect_same_profile"},
		{"internal deadline while observing", t.Context(), errors.Join(context.DeadlineExceeded, busy), nil, 1, "root_context_evidence_unreadable", "stop_and_report"},
		{"joined fault", ended, errors.Join(context.Canceled, busy, os.ErrPermission), nil, 1, "root_context_evidence_unreadable", "stop_and_report"},
		{"cleanup fault", ended, &reconciliationCleanupError{cause: errors.Join(context.Canceled, busy)}, nil, 1, "root_context_evidence_unreadable", "stop_and_report"},
		{"store close fault after interruption", ended, errors.Join(context.Canceled, busy), closeFault, 1, "root_context_evidence_unreadable", "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			observed := reconcilefailure.Observation(test.ctx, test.cause)
			// confirmContext classifies the gate result again with store.Close.
			classified := reconcilefailure.Native(test.ctx, errors.Join(observed, test.closeErr))
			if !errors.Is(classified, test.cause) {
				t.Fatal("runtime classification lost its cause")
			}
			failure, next, code := gatewayfailure.Project(classified)
			if code != test.code || failure != test.failure || next != test.next {
				t.Fatalf("%v: code%d failure%s next%s", classified, code, failure, next)
			}
		})
	}
}

func TestGatewayRootContextNotRequiredCannotHideCleanupFault(t *testing.T) {
	failure, next, code := gatewayfailure.Project(taskdir.ErrRootContextNotRequired)
	if failure != "root_context_not_required" || next != "run_gateway_doctor" || code != 1 {
		t.Fatalf("no-op guidance: %s %s exit%d", failure, next, code)
	}
	failure, next, code = gatewayfailure.Project(errors.Join(taskdir.ErrRootContextNotRequired, os.ErrPermission))
	if failure != "root_context_evidence_unreadable" || next != "stop_and_report" || code != 1 {
		t.Fatalf("no-op hid cleanup fault: %s %s exit%d", failure, next, code)
	}
}

func TestGatewayRootContextPrepareMalformedRequestIsEvidenceFault(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	dir := filepath.Join(root, "tasks", strings.Repeat("a", 32))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.json"), []byte("{\"partial\":"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	response, code := runReconciliation(t, root, input.Arguments{Action: "repair-context"}, deps)
	if code != 1 || response.Failure != "root_context_evidence_unreadable" || response.NextAction != "stop_and_report" {
		t.Fatalf("prepare hid malformed canonical evidence: exit%d %+v", code, response)
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("failed prepare changed root: %v", err)
	}
}

func TestGatewayRootContextStaleChallengeRequiresNewPrepare(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	challenge := "a" + prepared.RootContext.Challenge[1:]
	if challenge == prepared.RootContext.Challenge {
		challenge = "b" + challenge[1:]
	}
	deps.RootContextGate = &reconciliationGate{}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	response, code := runReconciliation(t, root, input.Arguments{Action: "repair-context", ConfirmContext: challenge, OfflineConfirmed: true}, deps)
	if code != 1 || response.Failure != "root_context_challenge_stale" || response.NextAction != "prepare_root_context_reconciliation" {
		t.Fatalf("stale challenge guidance: exit%d %+v", code, response)
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("stale confirmation changed root: %v", err)
	}
}

func TestGatewayRootContextMatchingLegacyDoesNotNeedHistory(t *testing.T) {
	root, client, deps := repairfixture.New(t)
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	observed, tokenErr := reader.InspectConnectorContext(t.Context(), "")
	if err = errors.Join(tokenErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	client.Local.DelegateRootContext = observed.RootToken
	if err = os.Remove(filepath.Join(root, "infrastructure", "intent-00000000000000000001.json")); err != nil {
		t.Fatal(err)
	}
	response, code := runReconciliation(t, root, input.Arguments{Action: "repair-context"}, deps)
	if code != 1 || response.Failure != "root_context_not_required" {
		t.Fatalf("matching legacy context required history: exit%d %+v", code, response)
	}
}

func TestGatewayRootContextBindingMismatchKeepsIdentityGuidance(t *testing.T) {
	root, client, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	deps.RootContextGate = &reconciliationGate{}
	if response, code := runReconciliation(t, root, input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}, deps); code != 0 {
		t.Fatalf("fixture repair: exit%d %+v", code, response)
	}
	wrong := strings.Repeat("a", 64)
	if wrong == client.Local.DelegateRootContext {
		wrong = strings.Repeat("b", 64)
	}
	client.Local.DelegateRootContext = wrong
	response, code := runReconciliation(t, root, input.Arguments{Action: "repair-context"}, deps)
	if code != 1 || response.Failure != "native_context_changed" || response.NextAction != "stop_and_report" {
		t.Fatalf("identity mismatch became unreadable evidence: exit%d %+v", code, response)
	}
}

func TestGatewayRootContextDefaultGateNeverInitializesSupervisor(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	prepared, code := runReconciliation(t, root, input.Arguments{Action: "repair-context"}, deps)
	if code != 0 || prepared.RootContext == nil {
		t.Fatalf("prepare: exit%d %+v", code, prepared)
	}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, code = runReconciliation(t, root, input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}, deps)
	if code == 0 {
		t.Fatal("missing existing supervisor accepted")
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("refusal changed root: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, ".supervisor", "bootstrap.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("confirmation provisioned supervisor: %v", err)
	}
}

func TestGatewayRootContextPendingDoesNotHideFault(t *testing.T) {
	for _, pending := range []error{reconcilefailure.ErrRootContextRuntime, reconcilefailure.ErrRootContextTransition} {
		_, _, code := gatewayfailure.Project(pending)
		if code != 3 {
			t.Fatalf("clean pending lost: %v exit%d", pending, code)
		}
		failure, next, code := gatewayfailure.Project(errors.Join(pending, os.ErrPermission))
		if code != 1 || failure != "root_context_evidence_unreadable" || next != "stop_and_report" {
			t.Fatalf("joined fault hidden: %v code%d failure=%s next=%s", pending, code, failure, next)
		}
	}
	for _, pending := range []error{upgradestate.ErrPrivateUpgradePending, restartstate.ErrPrivateRuntimeRestartPending} {
		if !reconcilefailure.TransitionOnly(pending) || reconcilefailure.TransitionOnly(errors.Join(pending, os.ErrPermission)) {
			t.Fatalf("transition/fault classification lost: %v", pending)
		}
	}
}

func TestGatewayRootContextCancelledConfirmIsInterruption(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	path := filepath.Join(root, "root.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(testcontext.Bounded(t))
	defer cancel()
	deps.RootContextGate = &reconciliationGate{cancel: cancel}
	var stdout, stderr bytes.Buffer
	code := gatewaycommand.Run(ctx, input.Arguments{Action: "repair-context", ConfirmContext: prepared.RootContext.Challenge, OfflineConfirmed: true}, root, true, &stdout, &stderr, deps)
	var response gatewayreply.Response
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if code != 1 || response.Failure != "gateway_operation_interrupted" || response.NextAction != "inspect_same_profile" {
		t.Fatalf("cancelled confirmation: exit%d %+v", code, response)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("cancelled confirmation changed root record: %v", err)
	}
}

func assertPublicFailure(t *testing.T, ctx context.Context, err error, failure, next string, code int) {
	t.Helper()
	gotFailure, gotNext, gotCode := gatewayfailure.Project(reconcilefailure.Native(ctx, err))
	if gotFailure != failure || gotNext != next || gotCode != code {
		t.Fatalf("%v projected %s/%s/exit%d, want %s/%s/exit%d", err, gotFailure, gotNext, gotCode, failure, next, code)
	}
}

// Regression (#212): an ended runtime-gate pin check was joined with an
// identity mismatch and reported as unreadable evidence.
func TestGatewayRootContextGatePinKeepsInterruption(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	store := repairfixture.Store(t, root, deps)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, expire := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer expire()
	for _, ended := range []context.Context{canceled, expired} {
		err = rootpin.Require(ended, store, pin)
		if !prooferr.ContextInterruptionOnly(err) {
			t.Fatalf("ended gate pin = %v, want pure interruption", err)
		}
		assertPublicFailure(t, ended, err, "gateway_operation_interrupted", "inspect_same_profile", 1)
	}
	err = rootpin.Require(t.Context(), store, taskdir.RootPin{})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed pin lost identity mismatch: %v", err)
	}
	assertPublicFailure(t, t.Context(), err, "native_context_changed", "stop_and_report", 1)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	assertPublicFailure(t, t.Context(), rootpin.Require(t.Context(), store, pin), "root_context_evidence_unreadable", "stop_and_report", 1)
}

func TestGatewayRootContextGatePinKeepsNativeFault(t *testing.T) {
	root, _, deps := repairfixture.New(t)
	store := repairfixture.Store(t, root, deps)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(store.Root)
	if err = os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if restoreErr := os.Chmod(parent, 0o700); restoreErr != nil {
			t.Error(restoreErr)
		}
	})

	err = rootpin.Require(t.Context(), store, pin)
	if !errors.Is(err, os.ErrPermission) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("gate pin error = %v, want permission failure without an identity verdict", err)
	}
	assertPublicFailure(t, t.Context(), err, "root_context_evidence_unreadable", "stop_and_report", 1)
}

// postCommitCancelGate ends the caller's context after the commit callback
// returns, then runs the production closing pin check.
type postCommitCancelGate struct {
	store  *taskdir.Store
	cancel context.CancelFunc
}

func (g postCommitCancelGate) WithQuiescentRoot(ctx context.Context, expected taskdir.RootPin, apply func(context.Context) error) error {
	if err := apply(ctx); err != nil {
		return err
	}
	g.cancel()
	return rootpin.Require(ctx, g.store, expected)
}

// Regression (#212): an interruption after the binding committed reported
// unreadable evidence. It must report the interruption, and passive prepare
// must then show the committed binding instead of asking for confirmation.
func TestGatewayRootContextPostCommitInterruptionIsRecoverable(t *testing.T) {
	root, client, deps := repairfixture.New(t)
	prepared := preparedReconciliation(t, root, deps)
	store := repairfixture.Store(t, root, deps)
	ctx, cancel := context.WithCancel(testcontext.Bounded(t))
	defer cancel()
	gate := postCommitCancelGate{store: store, cancel: cancel}
	result, err := store.ConfirmRootContextReconciliation(ctx, client.Local.DelegateRootContext, prepared.RootContext.Origin, prepared.RootContext.Challenge, true, gate)
	if result != (rootbinding.Reconciliation{}) {
		t.Errorf("interrupted gate returned a confirmation: %+v", result)
	}
	assertPublicFailure(t, ctx, errors.Join(err, store.Close()), "gateway_operation_interrupted", "inspect_same_profile", 1)
	if again := committedReconciliation(t, root, deps); again.RootContext.Challenge != prepared.RootContext.Challenge {
		t.Fatalf("passive prepare after interrupted commit changed challenge: %+v", again.RootContext)
	}
}
