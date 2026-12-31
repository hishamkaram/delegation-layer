package event

const (
	Session        = "session"
	AgentStart     = "agent_start"
	AgentEnd       = "agent_end"
	TurnStart      = "turn_start"
	TurnEnd        = "turn_end"
	MessageStart   = "message_start"
	MessageUpdate  = "message_update"
	MessageEnd     = "message_end"
	AutoRetryStart = "auto_retry_start"
	AutoRetryEnd   = "auto_retry_end"
	AgentSettled   = "agent_settled"
	Error          = "error"

	CompactionStart = "compaction_start"
	CompactionEnd   = "compaction_end"

	// RPC mode adds the answer to a command and the state of the message queues.
	Response    = "response"
	QueueUpdate = "queue_update"
)

// Lifecycle reports whether typeName opens or closes a part of a run.
func Lifecycle(typeName string) bool {
	switch typeName {
	case Session, AgentStart, AgentEnd, TurnStart, TurnEnd, MessageStart, MessageUpdate, MessageEnd, AutoRetryStart, AutoRetryEnd, AgentSettled:
		return true
	default:
		return false
	}
}
