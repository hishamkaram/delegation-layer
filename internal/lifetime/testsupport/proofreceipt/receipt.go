//go:build linux || darwin

package proofreceipt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/fixturerecord"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
)

const (
	nativeProofReceiptEnv     = "DELEGATE_NATIVE_LIFETIME_RECEIPT"
	nativeProofRevisionEnv    = "DELEGATE_NATIVE_PROOF_REVISION"
	nativeProofPackageHashEnv = "DELEGATE_NATIVE_PROOF_PACKAGE_SHA256"
	nativeProofGateHashEnv    = "DELEGATE_NATIVE_PROOF_GATE_SHA256"
	nativeProofReceiptLimit   = 16 * 1024
	nativeProofSchemaVersion  = 2
	nativeProofEvidenceLimit  = 8
)

type Observation struct {
	Primitive       string
	Observed        string
	ScopeIdentifier string
}

type nativePrimitiveReceipt struct {
	SchemaVersion       int                       `json:"schema_version"`
	HostOS              string                    `json:"host_os"`
	HostKernel          string                    `json:"host_kernel"`
	Architecture        string                    `json:"architecture"`
	Backend             lifetimebackend.Kind      `json:"backend"`
	Assurance           lifetimebackend.Assurance `json:"assurance"`
	Test                string                    `json:"test"`
	Primitive           string                    `json:"primitive"`
	Observed            string                    `json:"observed"`
	PlanSHA256          string                    `json:"plan_sha256"`
	ScopeIdentitySHA256 string                    `json:"scope_identity_sha256"`
	Source              nativeSourceIdentity      `json:"source"`
	Binary              nativeBinaryIdentity      `json:"binary"`
	Verdict             string                    `json:"verdict"`
}

type nativeSourceIdentity struct {
	Revision      string `json:"revision"`
	PackageSHA256 string `json:"package_sha256"`
	GateSHA256    string `json:"gate_sha256"`
}

type nativeBinaryIdentity struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	GoVersion string `json:"go_version"`
}

type nativeAssuranceReceipt struct {
	SchemaVersion          int                       `json:"schema_version"`
	PrimitiveReceiptSHA256 string                    `json:"primitive_receipt_sha256"`
	Assurance              lifetimebackend.Assurance `json:"assurance"`
	Owner                  string                    `json:"owner"`
	Lease                  string                    `json:"lease"`
	Proof                  string                    `json:"proof"`
	UnresolvedLimits       []string                  `json:"unresolved_limits"`
}

type nativeFailureDetails struct {
	Code    string `json:"code"`
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

type Receipt struct {
	SchemaVersion      int                    `json:"schema_version"`
	ClaimClass         string                 `json:"claim_class"`
	PrimitiveReceipt   nativePrimitiveReceipt `json:"primitive_receipt"`
	AssuranceReceipt   nativeAssuranceReceipt `json:"assurance_receipt"`
	LastStage          string                 `json:"last_stage"`
	CleanupStatus      string                 `json:"cleanup_status"`
	RetainedEvidence   []string               `json:"retained_evidence"`
	UnresolvedEvidence []string               `json:"unresolved_evidence"`
	Failure            nativeFailureDetails   `json:"failure"`
	Verdict            string                 `json:"verdict"`
}

func Run(t *testing.T, exercise func(*testing.T, lifetimeplan.Plan, *Receipt) Observation) {
	outputPath := os.Getenv(nativeProofReceiptEnv)
	if outputPath == "" {
		t.Skip("native proof is exercised by make acceptance-native-lifetime; that gate rejects a missing receipt")
	}
	receipt := newNativeBackendProofReceipt(t, outputPath)
	if !filepath.IsAbs(outputPath) {
		t.Fatalf("%s must be an absolute path", nativeProofReceiptEnv)
	}
	populateNativeProofIdentities(t, receipt)
	plan := prepareNativeProofPlan(t, receipt)
	if !Expected(plan) {
		t.Fatalf("Prepare selected unexpected native backend %s/%s on %s", plan.Kind(), plan.Assurance(), runtime.GOOS)
	}
	receipt.setStage("backend-exercise-started")
	observation := exercise(t, plan, receipt)
	receipt.PrimitiveReceipt.Primitive = observation.Primitive
	receipt.PrimitiveReceipt.Observed = observation.Observed
	receipt.PrimitiveReceipt.ScopeIdentitySHA256 = nativeProofDigest(observation.ScopeIdentifier)
	receipt.PrimitiveReceipt.Verdict = "passed"
	receipt.setStage("backend-exercise-complete")
	receipt.AssuranceReceipt = nativeProofAssurance(t, receipt.PrimitiveReceipt, plan)
	receipt.setStage("scope-released")
}

func newNativeBackendProofReceipt(t *testing.T, outputPath string) *Receipt {
	t.Helper()
	receipt := &Receipt{
		SchemaVersion:      nativeProofSchemaVersion,
		ClaimClass:         "native-lifetime",
		LastStage:          "receipt-finalizer-installed",
		CleanupStatus:      "pending",
		RetainedEvidence:   []string{},
		UnresolvedEvidence: []string{},
		Failure: nativeFailureDetails{
			Code:    "pending",
			Stage:   "receipt-finalizer-installed",
			Message: "native lifetime proof is still running",
		},
		Verdict: "inconclusive",
		PrimitiveReceipt: nativePrimitiveReceipt{
			SchemaVersion: nativeProofSchemaVersion,
			HostOS:        runtime.GOOS,
			Architecture:  runtime.GOARCH,
			Test:          "TestNativeBackendProof",
			Verdict:       "inconclusive",
		},
	}
	t.Cleanup(func() {
		finalizeNativeBackendProofReceipt(t, receipt)
		if err := writeNativeBackendProofReceipt(outputPath, *receipt); err != nil {
			t.Errorf("write native backend proof receipt: %v", err)
		}
	})
	return receipt
}

func (r *Receipt) setStage(stage string) {
	if r == nil || stage == "" {
		return
	}
	r.LastStage = stage
}

func (r *Receipt) addEvidence(target *[]string, value string) {
	if r == nil || target == nil || value == "" {
		return
	}
	for _, existing := range *target {
		if existing == value {
			return
		}
	}
	if len(*target) >= nativeProofEvidenceLimit {
		return
	}
	*target = append(*target, value)
}

func nativeProofScopeIdentity(scope *lifetime.Scope) string {
	if scope == nil {
		return "unknown"
	}
	return nativeProofDigest(scope.Reference().Identifier())
}

func (r *Receipt) setFailure(code, stage, message string) {
	if r == nil {
		return
	}
	r.Failure = nativeFailureDetails{Code: code, Stage: stage, Message: message}
}

func DestroyFailure(receipt *Receipt, scope *lifetime.Scope) {
	if receipt == nil {
		return
	}
	receipt.setStage("cleanup-destroy")
	receipt.CleanupStatus = "scope-retained"
	receipt.addEvidence(&receipt.RetainedEvidence, "native-scope:"+nativeProofScopeIdentity(scope))
	receipt.addEvidence(&receipt.RetainedEvidence, "native-scope-handle:release-pending")
	receipt.addEvidence(&receipt.UnresolvedEvidence, "destroy-empty-failed")
	receipt.setFailure("destroy-empty-failed", receipt.LastStage, "native scope and handle retained after failed destruction")
}

func ReleaseFailure(receipt *Receipt, scope *lifetime.Scope) {
	if receipt == nil {
		return
	}
	receipt.setStage("cleanup-release")
	receipt.CleanupStatus = "handle-retained"
	receipt.addEvidence(&receipt.RetainedEvidence, "native-scope-handle:release-pending")
	receipt.addEvidence(&receipt.UnresolvedEvidence, "scope-handle-release-failed")
	receipt.addEvidence(&receipt.UnresolvedEvidence, "native-scope:"+nativeProofScopeIdentity(scope))
	receipt.setFailure("scope-handle-release-failed", receipt.LastStage, "native scope handle retained after failed release")
}

func Released(receipt *Receipt) {
	if receipt == nil {
		return
	}
	receipt.CleanupStatus = "released"
	receipt.setStage("scope-released")
}

func finalizeNativeBackendProofReceipt(t *testing.T, receipt *Receipt) {
	t.Helper()
	if receipt.LastStage == "" {
		receipt.LastStage = "receipt-finalizer-installed"
	}
	if receipt.CleanupStatus == "pending" {
		receipt.CleanupStatus = "not-attempted"
		receipt.addEvidence(&receipt.UnresolvedEvidence, "native-scope-cleanup-not-reached")
	}
	failed := t.Failed()
	if !failed && receipt.CleanupStatus != "released" {
		t.Errorf("native proof finalization did not release the scope")
		receipt.setFailure("incomplete-finalization", receipt.LastStage, "native proof did not reach released cleanup status")
		failed = true
	}
	if failed {
		if receipt.Failure.Code == "pending" || receipt.Failure.Code == "none" {
			receipt.setFailure("test-failed", receipt.LastStage, "native lifetime proof test failed")
		}
		receipt.Verdict = "failed"
		receipt.PrimitiveReceipt.Verdict = "failed"
	} else {
		receipt.Failure = nativeFailureDetails{Code: "none", Stage: "", Message: ""}
		receipt.Verdict = "passed"
		receipt.PrimitiveReceipt.Verdict = "passed"
	}
	if receipt.AssuranceReceipt.SchemaVersion != 0 {
		primitiveBytes, err := json.Marshal(receipt.PrimitiveReceipt)
		if err != nil {
			t.Errorf("rebind primitive receipt: %v", err)
		} else {
			receipt.AssuranceReceipt.PrimitiveReceiptSHA256 = nativeProofBytesDigest(primitiveBytes)
		}
	}
}

func prepareNativeProofPlan(t *testing.T, receipt *Receipt) lifetimeplan.Plan {
	t.Helper()
	plan, err := lifetime.Prepare("native-proof", "test", "backend-"+strconv.Itoa(os.Getpid()))
	if err != nil {
		t.Fatalf("Prepare selected native backend: %v", err)
	}
	receipt.PrimitiveReceipt.Backend = plan.Kind()
	receipt.PrimitiveReceipt.Assurance = plan.Assurance()
	receipt.PrimitiveReceipt.PlanSHA256 = nativeProofDigest(string(plan.Kind()) + "\x00" + string(plan.Assurance()) + "\x00" + plan.Identifier())
	receipt.setStage("plan-prepared")
	return plan
}

func nativeProofAssurance(t *testing.T, primitive nativePrimitiveReceipt, plan lifetimeplan.Plan) nativeAssuranceReceipt {
	t.Helper()
	primitiveBytes, err := json.Marshal(primitive)
	if err != nil {
		t.Fatalf("encode primitive receipt for assurance binding: %v", err)
	}
	return nativeAssuranceReceipt{
		SchemaVersion:          1,
		PrimitiveReceiptSHA256: nativeProofBytesDigest(primitiveBytes),
		Assurance:              plan.Assurance(),
		Owner:                  "native proof test process",
		Lease:                  "test invocation owns the created scope until cleanup",
		Proof:                  "production Prepare selected the backend; CreatePrepared created it; the observed child was waited and the scope was proven empty before destruction",
		UnresolvedLimits:       nativeProofLimits(plan.Kind()),
	}
}

func writeNativeBackendProofReceipt(path string, receipt Receipt) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("receipt path is not absolute")
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > nativeProofReceiptLimit {
		return fmt.Errorf("receipt exceeds %d-byte limit", nativeProofReceiptLimit)
	}
	return fixturerecord.Publish(path, true, func(writer io.Writer) error {
		written, writeErr := writer.Write(data)
		if writeErr == nil && written != len(data) {
			writeErr = io.ErrShortWrite
		}
		return writeErr
	})
}

func nativeProofDigest(value string) string {
	return nativeProofBytesDigest([]byte(value))
}

func nativeProofBytesDigest(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func isNativeProofDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func isNativeProofRevision(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func nativeProofLimits(kind lifetimebackend.Kind) []string {
	limits := []string{
		"fixture_only_no_live_provider_acceptance",
		"application_lifetime_owner_lease_not_exercised",
	}
	if kind == lifetimebackend.KindProcessGroup {
		limits = append(limits, "cooperative_scope_owner_loss_remains_unverifiable")
	} else {
		limits = append(limits, "cgroup_proof_limited_to_recorded_kernel_and_exercised_primitive")
	}
	return limits
}

func Expected(plan lifetimeplan.Plan) bool {
	switch runtime.GOOS {
	case "linux":
		return plan.Kind() == lifetimebackend.KindCgroupV2 && plan.Assurance() == lifetimebackend.AssuranceExact ||
			plan.Kind() == lifetimebackend.KindProcessGroup && plan.Assurance() == lifetimebackend.AssuranceCooperative
	case "darwin":
		return plan.Kind() == lifetimebackend.KindProcessGroup && plan.Assurance() == lifetimebackend.AssuranceCooperative
	default:
		return false
	}
}
