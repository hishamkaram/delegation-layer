package stream

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const (
	claudeOriginUnclassified = "unclassified"
	maxResultUserMessages    = 4096
	maxUserMessageIDBytes    = 128
)

// guidanceReceipt names the host messages one result accounts for.
type guidanceReceipt struct {
	read    []string
	blocked []string
	// unanswered marks a result that ran no turn, so it settles nothing.
	unanswered bool
}

// acceptsGuidance reports whether the immutable policy accepts messages sent
// while the task runs.
func (a *completionAttribution) acceptsGuidance() bool { return a != nil && a.guidance }

// decodeCompletion reads one result's typed metadata under the immutable policy.
func (a *completionAttribution) decodeCompletion(value providerjson.Value) (claudeResultCompletion, error) {
	completion, err := decodeClaudeResultCompletion(value, a.advisoryWire())
	if err != nil || !a.acceptsGuidance() {
		return completion, err
	}
	completion.userMessages, err = decodeUserMessages(value)
	return completion, err
}

func decodeUserMessages(value providerjson.Value) ([]string, error) {
	fields, err := value.Object("user_message_uuids")
	if err != nil {
		return nil, errors.New("result user_message_uuids is ambiguous")
	}
	list, ok := fields["user_message_uuids"]
	if !ok || providerjson.IsBoundedNull(list) {
		return nil, nil
	}
	var ids []string
	err = list.Array(func(element providerjson.Value) error {
		id, idErr := element.String(maxUserMessageIDBytes)
		if idErr != nil || !streamfield.ValidText(id) || len(ids) >= maxResultUserMessages {
			return errors.New("invalid message identity")
		}
		ids = append(ids, id)
		return nil
	})
	if err != nil {
		return nil, errors.New("result user_message_uuids is not a bounded array of strings")
	}
	return ids, nil
}

// observeGuidance takes from a principal or later result what it states about
// host input. A stated queued turn is work still to come, not a failure.
func (a *completionAttribution) observeGuidance(completion *claudeResultCompletion) {
	if !a.guidance {
		return
	}
	a.queued = completion.queuedTurns != nil && *completion.queuedTurns != 0
	completion.queuedTurns = nil
	a.receipt = guidanceReceipt{}
	if completion.answeredTurns {
		a.receipt.read = completion.userMessages
	}
}

func (a *completionAttribution) takeReceipt() guidanceReceipt {
	if a == nil {
		return guidanceReceipt{}
	}
	receipt := a.receipt
	a.receipt = guidanceReceipt{}
	return receipt
}

// answersGuidance reports whether a later result belongs to guidance.
func (a *completionAttribution) answersGuidance(completion claudeResultCompletion) bool {
	if !a.guidance || len(completion.userMessages) == 0 || completion.origin.subkindPresent {
		return false
	}
	return !completion.origin.present || completion.origin.kind == claudeOriginHuman || completion.origin.kind == claudeOriginUnclassified
}

func (a *completionAttribution) followUpOrigin(completion claudeResultCompletion) answers.Origin {
	if a.answersGuidance(completion) {
		return answers.Guidance
	}
	return answers.TaskNotification
}

// settleUnansweredGuidance handles a guidance result that ran no turn: a hook
// blocked the message, or Claude had nothing to say. It closes the cycle its
// own init opened and never touches a pending background answer.
func (a *completionAttribution) settleUnansweredGuidance(result clresult.Record, completion claudeResultCompletion) bool {
	if !a.answersGuidance(completion) || !completion.zeroTurns {
		return false
	}
	refusal := a.resultRefusal(result)
	stated := completion.terminalReason != "" || completion.terminalUnsupported
	blocked := refusal == "" && !stated && result.StopReasonNull
	if !blocked && refusal != refusalEmpty {
		return false
	}
	if blocked {
		a.receipt.blocked = completion.userMessages
	}
	a.receipt.unanswered = true
	if !a.cycleMessages {
		a.cycleOpen, a.cycleInit = false, false
	}
	return true
}
