package sealpredicate

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// PredicateDecision selects a validated raw file or deterministic refusal bytes.
// The publisher must verify the seal's entire evidence set before evaluation
// and stream RawPath through its rooted store, never trust a caller's payload.
type PredicateDecision struct {
	Verdict         string
	PayloadBasename string
	RawPath         string
	PayloadContent  []byte
}

// EvaluateRegisteredPredicate is a pure interpretation of validated seal fields.
// Exact raw bytes are verified separately by taskdir and never loaded here.
func EvaluateRegisteredPredicate(ref predicateref.PredicateRef, seal *exitrecord.ProviderExitRecord) (PredicateDecision, error) {
	if !ref.Equal(predicateref.FixturePredicateRef()) {
		return PredicateDecision{}, task.ErrIncompatiblePredicate
	}
	if seal == nil {
		return PredicateDecision{}, task.ErrNoSeal
	}
	if err := exitrecord.ValidateProviderExitRecord(seal); err != nil {
		return PredicateDecision{}, err
	}
	if !ref.Equal(seal.Predicate) {
		return PredicateDecision{}, recordfault.ErrIdentityMismatch
	}
	if reason := fixtureRefusal(seal); reason != "" {
		return PredicateDecision{Verdict: task.VerdictRejected, PayloadBasename: "publish.reject", PayloadContent: []byte(reason)}, nil
	}
	return PredicateDecision{Verdict: task.VerdictCommitted, PayloadBasename: "result.txt", RawPath: "raw/stdout"}, nil
}

func fixtureRefusal(seal *exitrecord.ProviderExitRecord) string {
	if seal.InvocationState == exitrecord.InvocationStartFailed {
		return "start_failed: " + seal.Error
	}
	if seal.Error != "" {
		return "capture_error: " + seal.Error
	}
	if seal.ExitCode != 0 {
		return fmt.Sprintf("provider_exit: %d", seal.ExitCode)
	}
	// The validator guarantees this strictly ordered complete manifest.
	if seal.RawManifest[1].Size == 0 {
		return "empty_answer"
	}
	return ""
}

// EvaluateFixturePredicate is a byte-slice convenience for bounded unit fixtures.
// Production collectors use EvaluateRegisteredPredicate and stream raw files.
func EvaluateFixturePredicate(seal *exitrecord.ProviderExitRecord, rawStdoutContent []byte) (verdict string, payloadBasename string, payloadContent []byte, err error) {
	decision, err := EvaluateRegisteredPredicate(predicateref.FixturePredicateRef(), seal)
	if err != nil {
		return "", "", nil, err
	}
	entry := seal.RawManifest[1]
	if entry.Size != int64(len(rawStdoutContent)) || entry.SHA256 != taskdigest.ComputeSHA256(rawStdoutContent) {
		return "", "", nil, task.ErrEvidenceFault
	}
	if decision.RawPath != "" {
		return decision.Verdict, decision.PayloadBasename, rawStdoutContent, nil
	}
	return decision.Verdict, decision.PayloadBasename, decision.PayloadContent, nil
}
