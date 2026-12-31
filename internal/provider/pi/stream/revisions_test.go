package stream

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
)

// priorCurrentWire lists, per mode, every earlier revision that reads the
// current wire and keeps its pre-v9 evidence policy frozen.
func priorCurrentWire(mode string) []predicate.Interpreter {
	if mode == picontract.ModeReadOnly {
		return []predicate.Interpreter{NewPreOutcomeInterpreter(mode), NewHistoricalV5Interpreter(mode)}
	}
	return []predicate.Interpreter{NewPreOutcomeInterpreter(mode), NewHistoricalV7Interpreter(mode), NewHistoricalV5Interpreter(mode)}
}

func TestPiPriorCurrentRevisionsKeepTheirFrozenEvidencePolicy(t *testing.T) {
	base := pievidence.Stream(pifixture.UUID, "frozen answer", true)
	retried := piNativeRetryStream(pifixture.UUID, "frozen retry", true)
	retryFailed := []byte(strings.Replace(string(retried), `"auto_retry_end","attempt":1,"success":true`, `"auto_retry_end","attempt":1,"success":false`, 1))
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		for _, interpreter := range priorCurrentWire(mode) {
			ref := interpreter.Reference()
			t.Run(mode+"/v"+ref.Version, func(t *testing.T) {
				// Frozen bytes and interpretation: explicit native failure fields were
				// not selected, so otherwise complete evidence still commits.
				pievidence.RequireCommitted(t, pievidence.Evaluate(t, interpreter, pievidence.WithLines(base, `{"type":"agent_settled","aborted":true}`)), "frozen answer")
				pievidence.RequireCommitted(t, pievidence.Evaluate(t, interpreter, pievidence.WithLines(base, `{"type":"agent_settled","aborted":"x","aborted":null}`)), "frozen answer")
				pievidence.RequireCommitted(t, pievidence.Evaluate(t, interpreter, retryFailed), "frozen retry")
				// The display event keeps the generic unknown-lifecycle rejection
				// before and after settlement.
				pievidence.RequireRejected(t, pievidence.Evaluate(t, interpreter, pievidence.WithLines(base, `{"type":"session_info_changed","name":"x"}`)), refusalMalformed)
				pievidence.RequireRejected(t, pievidence.Evaluate(t, interpreter, pievidence.WithLines(base, `{"type":"agent_settled"}`, `{"type":"session_info_changed"}`)), refusalMalformed)
			})
		}
	}
}

func TestPiPriorCurrentRevisionsAreReplayOnly(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		current := NewInterpreter(mode).Reference()
		for _, interpreter := range append(priorCurrentWire(mode), NewHistoricalV9Interpreter(mode)) {
			recoverable, ok := interpreter.(predicate.RecoveryInterpreter)
			if !ok {
				t.Fatalf("v%s interpreter does not expose recovery", interpreter.Reference().Version)
			}
			if recoverable.CanRecover(current) || recoverable.CanRecover(interpreter.Reference()) {
				t.Fatalf("v%s interpreter became a recovery target", interpreter.Reference().Version)
			}
			_, err := recoverable.Recover(predicate.Input{Seal: pievidence.Seal(interpreter.Reference(), nil, nil)}, pievidence.Evidence{}, &bytes.Buffer{})
			if !errors.Is(err, task.ErrIncompatiblePredicate) {
				t.Fatalf("v%s Recover error=%v", interpreter.Reference().Version, err)
			}
		}
	}
}

func TestPiRecoveryReassessesPriorSealedEvidenceWithoutChangingTheSeal(t *testing.T) {
	complete := pievidence.Stream(pifixture.UUID, "sealed answer", true)
	abortedEvidence := pievidence.WithLines(complete, `{"type":"agent_settled","aborted":true}`)
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		current := NewInterpreter(mode)
		recovery, ok := current.(predicate.RecoveryInterpreter)
		if !ok {
			t.Fatal("current interpreter does not expose recovery")
		}
		for _, source := range picontract.RecoverableReferencesForMode(mode) {
			t.Run(mode+"/v"+source.Version, func(t *testing.T) {
				recoverFrom := func(stdout []byte) (taskinterpretation.Interpretation, string, exitrecord.ProviderExitRecord) {
					seal := pievidence.Seal(source, stdout, nil)
					var answer bytes.Buffer
					interpretation, err := recovery.Recover(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &answer)
					if err != nil {
						t.Fatal(err)
					}
					return interpretation, answer.String(), seal
				}
				// A sealed explicit abort must never recover into success.
				interpretation, answer, seal := recoverFrom(abortedEvidence)
				pievidence.RequireRejected(t, pievidence.Result{Interpretation: interpretation, Answer: answer}, refusalProviderFailed)
				if !seal.Predicate.Equal(source) {
					t.Fatalf("recovery mutated the sealed predicate: %+v", seal.Predicate)
				}
				// Compatible sealed wire that satisfies the new policy still recovers.
				interpretation, answer, _ = recoverFrom(pievidence.WithLines(complete, `{"type":"session_info_changed","name":"x"}`))
				pievidence.RequireCommitted(t, pievidence.Result{Interpretation: interpretation, Answer: answer}, "sealed answer")
			})
		}
	}
}

func TestPiV9ContractBindsOutcomePolicyAndPriorBytesStayDistinct(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		contract := picontract.ContractForVersion(mode, "9")
		for _, phrase := range []string{
			`"version":"9"`,
			"agent_settled.aborted=true",
			"auto_retry_end.success=false",
			"session_info_changed and thinking_level_changed",
		} {
			if !strings.Contains(contract, phrase) {
				t.Fatalf("%s v9 contract is missing %q", mode, phrase)
			}
		}
		prior := picontract.ContractForVersion(mode, picontract.PreOutcomeVersionForMode(mode))
		if prior == "" || prior == contract || strings.Contains(prior, "agent_settled.aborted") {
			t.Fatalf("%s prior contract changed or aliases v9", mode)
		}
		if picontract.ReferenceForVersion(mode, "9").Equal(picontract.PreOutcomeReferenceForMode(mode)) {
			t.Fatalf("%s v9 reference is not distinct", mode)
		}
	}
}

func TestPiV10ContractBindsExtensionMessagesAndV9BytesStayDistinct(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		contract, prior := picontract.Contract(mode), picontract.ContractForVersion(mode, "9")
		for _, phrase := range []string{`"version":"10"`, "with role custom are an extension message", "a turn with stopReason=length and no error does not reject"} {
			if strings.Count(contract, phrase) != 1 || strings.Contains(prior, phrase) {
				t.Fatalf("%s: phrase %q is not exactly in the v10 contract", mode, phrase)
			}
		}
		if picontract.ReferenceForMode(mode).SHA256 != picontract.ContractDigest(mode) {
			t.Fatalf("%s v10 reference is not bound to its contract", mode)
		}
	}
	if got, want := picontract.Version, "10"; got != want {
		t.Fatalf("exported adapter version=%q want %q", got, want)
	}
}
