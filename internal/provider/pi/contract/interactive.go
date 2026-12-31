package contract

import (
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// InteractiveVersion is the evidence policy of interactive tasks, which run
// Pi's RPC mode instead of its JSON mode.
const InteractiveVersion = "interactive-v1"

const interactiveContract = "pi rpc mode stdio v1: get_state binds one exact session before the brief is sent; the brief is one prompt that Pi must answer started; every event before that answer is ignored; one or more complete agent cycles follow, each judged by the ordinary v10 turn rules, including extension messages outside a turn and a later turn that supersedes one cut off by the output limit; the run is over at agent_settled with no later agent cycle or open compaction, and records after a later idle get_state answer change no answer; the newest turn must have ended with stopReason stop and nonblank text, agree with agent_end and not be aborted; every nonblank turn that ended with stop is an answer in order: one answer is published byte-exact, several as delegate responses v1 with origin guidance after a user message that follows the brief and caller otherwise; zero exit; extension select, confirm, input and editor requests are declined, or left alone once the run is over, and reported, and never answered for a person; a steering receipt is not compliance; interaction journal sealed alongside stdout and stderr\n"

// InteractiveReference returns the predicate of interactive tasks in mode.
func InteractiveReference(mode string) predicateref.PredicateRef {
	if !ValidMode(mode) {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{Adapter: Provider, Mode: mode, Version: InteractiveVersion, SHA256: taskdigest.ComputeSHA256([]byte(interactiveContract + mode + "\n"))}
}
