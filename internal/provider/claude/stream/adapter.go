package stream

import (
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// NewStreamInterpreter reuses the native Claude stream protocol for a caller-owned
// adapter contract under the frozen single-result completion policy. It is
// replay-only and never an offline recovery target. Preparation, predicate
// identity, and session ownership stay with that adapter; no task or evidence
// is relabelled as claude:print.
func NewStreamInterpreter(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	if err := predicateref.ValidatePredicateRef(reference); err != nil {
		return nil, err
	}
	if reference.Mode != clcontract.Mode && reference.Mode != clcontract.WorkspaceWriteMode {
		return nil, fmt.Errorf("unsupported Claude stream permission mode %q", reference.Mode)
	}
	return interpreter{mode: reference.Mode, streamReference: &reference}, nil
}

// NewAttributedStreamInterpreterWithRecovery binds a caller-owned stream
// reference to the frozen advisory completion policy described by
// AdvisoryNativeContractForMode: the caller's principal result is the answer, root
// provider-native background notification cycles must be attributed and
// settled before EOF, nested agent messages stay outside those cycles, only
// session identity and native permission are init authority, and an unknown
// completion reason is unsupported. The listed same-wire historical sources
// are used only by offline recovery; ordinary evaluation still requires the
// bound reference and recovery never rewrites the sealed input.
func NewAttributedStreamInterpreterWithRecovery(reference predicateref.PredicateRef, recoverySources ...predicateref.PredicateRef) (predicate.Interpreter, error) {
	return newAttributedStreamInterpreter(reference, clpolicyversion.Advisory, recoverySources)
}

func newAttributedStreamInterpreter(reference predicateref.PredicateRef, policy clpolicyversion.Completion, recoverySources []predicateref.PredicateRef) (predicate.Interpreter, error) {
	if err := predicateref.ValidatePredicateRef(reference); err != nil {
		return nil, err
	}
	if reference.Mode != clcontract.Mode && reference.Mode != clcontract.WorkspaceWriteMode {
		return nil, fmt.Errorf("unsupported Claude stream permission mode %q", reference.Mode)
	}
	for _, source := range recoverySources {
		if err := predicateref.ValidatePredicateRef(source); err != nil {
			return nil, err
		}
		if source.Mode != reference.Mode || source.Equal(reference) {
			return nil, fmt.Errorf("invalid Claude stream recovery source %s/%s", source.Adapter, source.Version)
		}
	}
	return interpreter{mode: reference.Mode, streamReference: &reference, recoverySources: slices.Clone(recoverySources), completion: policy}, nil
}

// NewFollowUpStreamInterpreterWithRecovery binds a caller-owned stream
// reference to the current follow-up completion policy described by
// ContractForMode: the principal and all accepted root follow-up results are the answer, root
// provider-native background notification cycles must be attributed and
// settled before EOF, nested agent messages stay outside those cycles, only
// session identity and native permission are init authority, and an unknown
// completion reason is unsupported. The listed same-wire historical sources
// are used only by offline recovery; ordinary evaluation still requires the
// bound reference and recovery never rewrites the sealed input.
func NewFollowUpStreamInterpreterWithRecovery(reference predicateref.PredicateRef, recoverySources ...predicateref.PredicateRef) (predicate.Interpreter, error) {
	return newAttributedStreamInterpreter(reference, clpolicyversion.FollowUp, recoverySources)
}

// NewProjectionStreamInterpreter replays a caller-owned stream reference
// sealed under the frozen follow-up policy described by
// ProjectionNativeContractForMode: follow-up answers are framed as under the
// current policy, a failed final request stays malformed, and no quota is
// correlated. It is replay-only and never a recovery source or target.
func NewProjectionStreamInterpreter(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	return newAttributedStreamInterpreter(reference, clpolicyversion.Projection, nil)
}

// NewGuidanceStreamInterpreter binds a caller-owned interactive reference to
// the guidance policy described by GuidanceInteractionContract. It recovers no
// earlier evidence.
func NewGuidanceStreamInterpreter(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	if err := predicateref.ValidatePredicateRef(reference); err != nil {
		return nil, err
	}
	if reference.Mode != clcontract.Mode && reference.Mode != clcontract.WorkspaceWriteMode {
		return nil, fmt.Errorf("unsupported Claude stream permission mode %q", reference.Mode)
	}
	return interactionInterpreter{mode: reference.Mode, reference: &reference, completion: clpolicyversion.Guidance}, nil
}

// NewScopedStreamInterpreter replays a caller-owned stream reference sealed
// under the frozen scoped policy and strict wire described by
// ScopedNativeContractForMode. It is replay-only and never a recovery target.
func NewScopedStreamInterpreter(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	if err := predicateref.ValidatePredicateRef(reference); err != nil {
		return nil, err
	}
	if reference.Mode != clcontract.Mode && reference.Mode != clcontract.WorkspaceWriteMode {
		return nil, fmt.Errorf("unsupported Claude stream permission mode %q", reference.Mode)
	}
	return interpreter{mode: reference.Mode, streamReference: &reference, completion: clpolicyversion.Scoped}, nil
}

// NewHistoricalStreamInterpreter replays the pre-issue47 current native
// Claude parser under a caller-owned adapter reference. It is intentionally
// separate from NewStreamInterpreter so fresh tasks always bind the corrected
// offset-streaming parser.
func NewHistoricalStreamInterpreter(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	if err := predicateref.ValidatePredicateRef(reference); err != nil {
		return nil, err
	}
	if reference.Mode != clcontract.Mode && reference.Mode != clcontract.WorkspaceWriteMode {
		return nil, fmt.Errorf("unsupported Claude stream permission mode %q", reference.Mode)
	}
	return interpreter{mode: reference.Mode, streamReference: &reference, historicalNativeCurrent: true}, nil
}
