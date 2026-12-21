package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestConnectorPublicPassiveResolveNeverSubmits(t *testing.T) {
	f := connectorfixture.Open(t)
	response, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
	if code != 0 || response.Connector == nil || response.Connector.Resolution != "existing" || response.Connector.Receipt == nil {
		t.Fatalf("resolve=%+v code=%d", response, code)
	}
	if response.Connector.Receipt.Origin != f.Origin {
		t.Fatal("receipt changed immutable origin")
	}
	if !slices.Equal(response.Connector.Features, []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature}) {
		t.Fatalf("passive resolve guessed root features: %v", response.Connector.Features)
	}
	if _, err := f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive resolve submitted: %v", err)
	}
	response, code = f.Public(t, invoke, "status", f.Request.TaskID)
	if code != 0 || response.Command != "status" {
		t.Fatalf("guarded status=%+v code=%d", response, code)
	}
	if _, err := f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("guarded status submitted: %v", err)
	}
}

func TestConnectorPublicMissingFenceIsPermanent(t *testing.T) {
	f := connectorfixture.Open(t)
	missing := strings.Repeat("e", 32)
	response, code := f.Public(t, invoke, "resolve", missing)
	if code != 0 || response.Connector.Resolution != "absent" {
		t.Fatalf("missing=%+v code=%d", response, code)
	}
	if refused, err := f.Store.ReadNamespaceRefusalContext(t.Context(), missing); err != nil || refused != nil {
		t.Fatalf("passive absence fenced ID: %+v %v", refused, err)
	}
	response, code = f.Public(t, invoke, "resolve", missing, "--fence-if-absent")
	if code != 0 || response.Connector.Resolution != "permanently_refused" {
		t.Fatalf("fence=%+v code=%d", response, code)
	}
	exists, err := f.Store.TaskEntryExists(missing)
	if err != nil || exists {
		t.Fatalf("absent fence fabricated task: %v %v", exists, err)
	}
	response, code = f.Public(t, invoke, "resolve", missing)
	if code != 0 || response.Connector.Resolution != "permanently_refused" {
		t.Fatalf("refusal lost: %+v code=%d", response, code)
	}
}

func TestConnectorPublicCancelReusesStableControlID(t *testing.T) {
	f := connectorfixture.Open(t)
	control := strings.Repeat("f", 32)
	for range 2 {
		response, code := f.Public(t, invoke, "cancel", f.Request.TaskID, "--id", control)
		if code != 0 {
			t.Fatalf("cancel=%+v code=%d", response, code)
		}
		if response.Stop != nil && (response.Stop.RequestID != control || !response.Stop.Requested || !response.Stop.Terminated) {
			t.Fatalf("fresh cancellation did not prove closure: %+v", response.Stop)
		}

	}
	stops, err := f.Task.ReadStopRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(stops) != 1 || stops[0].Request == nil || stops[0].Request.RequestID != control {
		t.Fatalf("cancel replay created another control: %+v", stops)
	}
}

func TestConnectorPublicResumeWrongSpecCannotReachPreparation(t *testing.T) {
	f := connectorfixture.Open(t)
	calls := 0
	deps := connectorDependencies()
	deps.PrepareProfile = func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		calls++
		return providerprofile.PreparedProfile{}, errors.New("unexpected preparation")
	}
	response, code := f.Public(t, withDependencies(deps), "resolve", f.Request.TaskID, "--resume-admission", "--expected-spec-sha256", strings.Repeat("b", 64))
	if code == 0 || calls != 0 {
		t.Fatalf("wrong spec reached recovery: code=%d calls=%d response=%+v", code, calls, response)
	}
	if _, err := f.Task.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrong spec submitted: %v", err)
	}
}

func TestConnectorPublicContextInspectDoesNotInitializeMissingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"context", "inspect", "--root", root, "--cwd", t.TempDir(), "--json"}, &stdout, &stderr, app.Dependencies{Environment: []string{}})
	if code == 0 {
		t.Fatalf("missing context succeeded: %s", stdout.String())
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspection initialized missing root: %v", err)
	}
}

func TestConnectorPublicResultRejectsHiddenCorruption(t *testing.T) {
	f := connectorfixture.Open(t)
	outcome := connectorfixture.Commit(t, f.Task, "answer and hidden tail")
	originFile := filepath.Join(t.TempDir(), "origin.json")
	data, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, originFile, data)
	descriptor, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"result", "read", f.Request.TaskID, "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--expected-origin", originFile, "--expected-descriptor", "-", "--offset", "0", "--limit", "6", "--json"}
	run := func() (controlresponse.Envelope, int) {
		deps := connectorDependencies()
		deps.Input = bytes.NewReader(descriptor)
		var stdout, stderr bytes.Buffer
		code := app.Run(args, &stdout, &stderr, deps)
		var response controlresponse.Envelope
		if readErr := json.Unmarshal(stdout.Bytes(), &response); readErr != nil {
			t.Fatalf("result output=%q stderr=%q: %v", stdout.String(), stderr.String(), readErr)
		}
		return response, code
	}
	response, code := run()
	if code != 0 || response.Connector.ResultRange == nil || string(response.Connector.ResultRange.Data) != "answer" {
		t.Fatalf("range=%+v code=%d", response, code)
	}
	payload, err := os.ReadFile(filepath.Join(f.Task.Dir, outcome.Payload.Basename))
	if err != nil {
		t.Fatal(err)
	}
	payload[len(payload)-1] ^= 1
	testfile.Write(t, filepath.Join(f.Task.Dir, outcome.Payload.Basename), payload)
	response, code = run()
	if code == 0 || response.Connector.ResultRange != nil {
		t.Fatalf("corrupt hidden tail released bytes: %+v code=%d", response, code)
	}
}

func TestConnectorPublicContextRequiresExplicitOriginRegistration(t *testing.T) {
	f := connectorfixture.Open(t)
	inspect := func(gateway string) controlresponse.Envelope {
		var stdout, stderr bytes.Buffer
		code := app.Run([]string{"context", "inspect", "--root", f.Store.Root, "--cwd", f.Request.CanonicalCwd, "--gateway-id", gateway, "--json"}, &stdout, &stderr, connectorDependencies())
		var response controlresponse.Envelope
		if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if code != 0 {
			t.Fatalf("context exit=%d response=%+v stderr=%q", code, response, stderr.String())
		}
		return response
	}
	missing := inspect("unregistered")
	if missing.Connector.OriginRegistered == nil || *missing.Connector.OriginRegistered || missing.Connector.OriginBarrier != nil {
		t.Fatalf("missing origin invented generation: %+v", missing.Connector)
	}
	open := inspect("gateway")
	if open.Connector.OriginRegistered == nil || !*open.Connector.OriginRegistered || open.Connector.OriginBarrier == nil || !open.Connector.OriginBarrier.AdmissionOpen {
		t.Fatalf("open origin missing: %+v", open.Connector)
	}
	_, err := f.Store.OriginBarrierContext(t.Context(), "gateway", "recovery-2", "generation", "generation-2", f.RootToken)
	if err != nil {
		t.Fatal(err)
	}
	closed := inspect("gateway")
	if closed.Connector.OriginBarrier == nil || closed.Connector.OriginBarrier.AdmissionOpen || closed.Connector.OriginBarrier.Generation != "generation-2" {
		t.Fatalf("closed origin hidden: %+v", closed.Connector)
	}
}

func TestConnectorWorkerStartRejectsProjectDirectorySubstitution(t *testing.T) {
	f := connectorfixture.Open(t)
	original := f.Request.CanonicalCwd
	retained := original + "-retained"
	if err := os.Rename(original, retained); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(original); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(retained, original); err != nil {
			t.Error(err)
		}
	})
	if err := os.Mkdir(original, 0o700); err != nil {
		t.Fatal(err)
	}
	permit, err := f.Task.PrepareStart(0)
	if permit != nil {
		t.Cleanup(func() {
			if releaseErr := permit.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		})
	}
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("substituted project obtained execution authority: %v", err)
	}
	if _, err = os.Lstat(filepath.Join(f.Task.Dir, "provider.start")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("substitution created start evidence: %v", err)
	}
}

func TestConnectorPublicResolveRecoversClosureAfterLostCancellationAck(t *testing.T) {
	f := connectorfixture.Open(t)
	control := strings.Repeat("f", 32)
	first, code := f.Public(t, invoke, "cancel", f.Request.TaskID, "--id", control)
	if code != 0 || first.Stop == nil || !first.Stop.Terminated {
		t.Fatalf("initial cancellation did not close prepared task: %+v code=%d", first, code)
	}
	duplicate, code := f.Public(t, invoke, "cancel", f.Request.TaskID, "--id", control)
	if code != 0 || duplicate.Stop != nil {
		t.Fatalf("duplicate intent was not preserved: %+v code=%d", duplicate, code)
	}
	observed, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
	if code != 0 || observed.Connector.ExecutionClosure == nil {
		t.Fatalf("lost cancellation ACK could not be resolved: %+v code=%d", observed, code)
	}
	request, err := f.Task.ReadStopRequest(control)
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	closure := observed.Connector.ExecutionClosure
	if closure.Kind != executionclosure.ConnectorClosureNeverStarted || closure.ReferenceSHA256 != taskdigest.ComputeSHA256(data) {
		t.Fatalf("closure references invented summary instead of stop owner evidence: %+v", closure)
	}
}

// Publication can precede the guardian's exact native worker Wait. Retrievable
// results and quota-releasing execution closure are independent observations.
func TestConnectorPublicAcceptedOutcomeDoesNotProveExecutionClosure(t *testing.T) {
	f := connectorfixture.Open(t)
	outcome := connectorfixture.Commit(t, f.Task, "accepted before worker lifetime closure")
	response, code := f.Public(t, invoke, "resolve", f.Request.TaskID)
	if code != 0 || response.Outcome == nil || response.Outcome.Verdict != outcome.Verdict {
		t.Fatalf("accepted outcome unavailable: code=%d response=%+v", code, response)
	}
	if response.Connector == nil || response.Connector.ExecutionClosure != nil || response.Connector.ExecutionClosurePending == "" {
		t.Fatalf("publication fabricated lifetime closure: %+v", response.Connector)
	}
}

func TestConnectorSuccessfulResponsesUseActualRootFeatures(t *testing.T) {
	f := connectorfixture.Open(t)
	for _, args := range [][]string{
		{"context", "inspect"},
		{"context", "enable-connector", "--offline-cutover-confirmed"},
		{"origin", "inventory", "--gateway-id", "gateway", "--generation", "generation", "--expected-root", f.RootToken},
	} {
		t.Run(strings.Join(args[:2], "_"), func(t *testing.T) {
			var output, diagnostics bytes.Buffer
			args = append(args, "--root", f.Store.Root, "--json")
			code := app.Run(args, &output, &diagnostics, connectorDependencies())
			var response controlresponse.Envelope
			if err := json.Unmarshal(output.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			features := []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature}
			if args[0] == "context" && args[1] == "inspect" {
				features = []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature, connectorfeature.WorkspaceFilesystemFeature, connectorfeature.NativeExecutionOptionsFeature, connectorfeature.ProjectTokenSHA256Feature, connectorfeature.GuardedContinuationFeature, connectorfeature.ScopedModelDiscoveryFeature, connectorfeature.OriginBindingFeature, connectorfeature.ExecutionBudgetFeature}
			}
			if code != 0 || response.Connector == nil || !slices.Equal(response.Connector.Features, features) {
				t.Fatalf("actual feature projection: code=%d response=%+v diagnostics=%s", code, response, diagnostics.String())
			}
		})
	}
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	response, code := operatorPartialFence(t, f, f.Request.TaskID, spec)
	if code != 0 || response.Connector == nil || !slices.Equal(response.Connector.Features, []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature}) {
		t.Fatalf("operator resolve guessed root features: code=%d response=%+v", code, response)
	}
}

func TestConnectorInspectionRejectsBrokenEnabledMutationAuthority(t *testing.T) {
	f := connectorfixture.Open(t)
	path := filepath.Join(f.Store.Root, "task-namespace.lock")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	code := app.Run([]string{"context", "inspect", "--root", f.Store.Root, "--json"}, &output, &diagnostics, connectorDependencies())
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if code != 1 || response.Connector == nil || response.Connector.RootToken != "" || response.Connector.ProjectToken != "" || len(response.Connector.Features) != 0 {
		t.Fatalf("broken enabled root advertised usable context: code=%d response=%+v diagnostics=%s", code, response, diagnostics.String())
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspection recreated required mutation lock: %v", err)
	}
}

// Ordinary result reads share committed-evidence verification with the guarded
// reader without requiring connector features or manufacturing a receipt.
