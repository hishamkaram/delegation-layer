package event

// piCurrentSelectedFields names the control fields the current parser reads
// for one event type. Fields selected only under the native-outcome policy
// stay unselected for earlier revisions so their replay is unchanged.
func piCurrentSelectedFields(typeName string, nativeOutcome bool) []string {
	switch typeName {
	case Session:
		return []string{"id", "version", "cwd"}
	case MessageStart, MessageEnd:
		return []string{"message"}
	case MessageUpdate:
		return []string{"assistantMessageEvent"}
	case TurnEnd:
		return []string{"message", "toolResults"}
	case AgentEnd:
		return []string{"messages"}
	case Error:
		return []string{"error"}
	case AgentSettled:
		if nativeOutcome {
			return []string{"aborted"}
		}
	case AutoRetryEnd:
		if nativeOutcome {
			return []string{"success"}
		}
	}
	return nil
}
