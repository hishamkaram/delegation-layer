package sessionref

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ContinuationSessionSource names where a continuation's provider session
// reference came from.
type ContinuationSessionSource string

const (
	// ContinuationSessionObserved is the predecessor's validated provider identity.
	ContinuationSessionObserved ContinuationSessionSource = "observed"
	// ContinuationSessionRecordedInput is the predecessor's own validated
	// requested PriorSession, used only when no provider identity was recorded.
	ContinuationSessionRecordedInput ContinuationSessionSource = "recorded_input"
)

// ErrPredecessorSessionAbsent marks a predecessor with neither a recorded
// provider identity nor its own requested prior session.
var ErrPredecessorSessionAbsent = errors.New("predecessor session is unavailable")

func ContinuationPrior(td *taskdir.TaskDir, predecessor *taskspec.TaskRecord) (*taskspec.PriorSession, error) {
	prior, _, err := ResolveContinuationSession(td, predecessor)
	return prior, err
}

// ResolveContinuationSession is the single session resolver for continuation
// admission and observation. The observed provider identity is preferred.
// Only genuine absence of provider.ref.json permits the predecessor's own
// validated immutable PriorSession, which is a requested input rather than an
// observed output. The result is always bound to the immediate predecessor.
func ResolveContinuationSession(td *taskdir.TaskDir, predecessor *taskspec.TaskRecord) (*taskspec.PriorSession, ContinuationSessionSource, error) {
	if td == nil || predecessor == nil {
		return nil, "", task.ErrInvariantFault
	}
	identity, absent, err := td.ReadProviderIdentityPresence()
	if err == nil {
		return FromEvidence(predecessor, identity, false)
	}
	if absent {
		recorded, _, recordErr := td.PreparedRecords()
		if recordErr != nil {
			return nil, "", recordErr
		}
		if recorded.TaskID != predecessor.TaskID {
			return nil, "", taskfault.ErrIdentityMismatch
		}
		prior, source, resolveErr := FromEvidence(recorded, nil, true)
		if resolveErr != nil {
			return nil, "", fmt.Errorf("%w: %w", resolveErr, err)
		}
		return prior, source, nil
	}
	return nil, "", fmt.Errorf("predecessor session is unavailable: %w", err)
}

// FromEvidence is the shared session selection policy for
// admission and read-only observation. Only validated record absence permits
// use of the predecessor's recorded input session.
func FromEvidence(predecessor *taskspec.TaskRecord, identity *providerref.ProviderRefRecord, absent bool) (*taskspec.PriorSession, ContinuationSessionSource, error) {
	if predecessor == nil {
		return nil, "", task.ErrInvariantFault
	}
	if identity != nil {
		return &taskspec.PriorSession{Provider: identity.Provider, ConversationID: identity.ConversationID, PredecessorTaskID: predecessor.TaskID}, ContinuationSessionObserved, nil
	}
	if !absent {
		return nil, "", task.ErrEvidenceFault
	}
	if requested := predecessor.PriorSession; requested != nil {
		return &taskspec.PriorSession{Provider: requested.Provider, ConversationID: requested.ConversationID, PredecessorTaskID: predecessor.TaskID}, ContinuationSessionRecordedInput, nil
	}
	return nil, "", ErrPredecessorSessionAbsent
}
