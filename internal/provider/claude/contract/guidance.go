package contract

// GuidanceInteractionContract is the current interactive-v9 contract: the
// frozen interactive-v8 bytes with guidanceInteractionEdits applied. Adapters
// that launch the same stream embed these bytes in their own references.
func GuidanceInteractionContract() string {
	return applyContractEdits(AuthenticationInteractionContract(), guidanceInteractionEdits())
}

const guidancePolicy = "; guidance: a message sent while the task runs is one user input with isSynthetic true, client_composed true, no origin, and a uuid formed from its message identity, and its text starts with one fixed line that quotes the unverified sender label, so it is never presented as typed by a person; a user event whose isReplay is true is an echo of host input, a receipt only, bound to the session and never a message, cycle, tool result, or answer; a control_response to a request that the host did not send is an echo of a host reply and changes nothing; a later result with origin absent, human, or unclassified, without subkind, and with a nonempty user_message_uuids answers guidance and follows the follow-up rules, except that it leaves any batch unchanged and that an empty zero-turn one is no answer; delivery proof: an echo of the uuid, or its presence in user_message_uuids of a result whose num_turns is above 0, proves that the message was read and never that it was followed; a guidance result that is successful, is not an error, has num_turns 0, a null stop_reason, no terminal_reason, and a nonempty text is input that a hook blocked: it rejects those messages, is never an answer, and leaves any batch unchanged; each message gets at most one final delivery state, and a message without proof is reported undelivered and never awaited; a question is unavailable and denied only when the initial system/init states a well-formed tools array without AskUserQuestion"

func guidanceInteractionEdits() []contractEdit {
	return []contractEdit{
		{"host clarification v8:", "host clarification and guidance v9:"},
		{"one initial user input;", "one initial user input and any number of later guidance inputs;"},
		{
			"input closes after the principal result, idle session, settled tracked agents, and settled follow-up cycles and batches, the closure is sticky, and end of stream requires the current session to be idle with no unsettled tracked agent, question, cycle, or batch;",
			"input closes after the principal result, a session explicitly reported idle, settled tracked agents, settled questions, settled follow-up cycles and batches, no queued turn stated by the latest result, and, when guidance was sent, any answer to one host control request written after the last guidance, the closure is sticky, and end of stream requires the same settlement except that control answer;",
		},
		{
			"later results need consecutive result_index and origin task-notification without subkind,",
			"later results need consecutive result_index and either origin task-notification without subkind or the guidance attribution below,",
		},
		{"queued_turn_count when present is 0,", "a nonzero queued_turn_count of the principal or a later result keeps the turn open until a later result states none,"},
		{"origin=caller|task-notification bytes=K", "origin=caller|task-notification|guidance bytes=K"},
		{AuthenticationPolicy, AuthenticationPolicy + guidancePolicy},
	}
}
