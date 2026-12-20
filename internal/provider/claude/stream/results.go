package stream

import (
	"encoding/json"

	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
)

func applyResultEvent(state *eventState, fields map[string]json.RawMessage) {
	if state.resultSeen {
		state.markSemantic("multiple result events")
		return
	}
	if !state.initSeen {
		state.markSemantic("result precedes system/init")
		return
	}
	result, err := clresult.Legacy(fields, state.init.sessionID)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.resultSeen = true
	state.result = result
}
