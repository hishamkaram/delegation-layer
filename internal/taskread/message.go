package taskread

// publicMessages state what each code alone proves, and one next step. Several
// owners share a code, so none of these texts names a cause. An owner that
// knows its cause has its own text in cause.go or sets Message.
var publicMessages = map[Code]string{
	InvalidRequest:            "The request is not valid for this command. Correct it using the command's --help, then run it again.",
	RootMismatch:              "The identity of a record, folder or state root is not the one that this command expects. Check --root and every token, ID and path given with the command.",
	TaskNotFound:              "This state root has no task with the given ID. Check the task ID and --root.",
	TaskPruned:                "Retention removed this task's history, so its records can no longer be read.",
	EvidenceInvalid:           "Saved records that this command needs are missing, changed or contradict each other. Keep them and report this failure.",
	SupervisorUnavailable:     "Delegate could not observe the task supervisor, so the task's current state is unknown. Run delegate supervisor status --json with the same root.",
	ObservationTimeout:        "The command reached its time limit before it finished. Run it again later.",
	ControlBusy:               "Another Delegate process holds a lock that this command needs. Run the same command again later.",
	UnsupportedFeature:        "These records use a format that this Delegate does not support. Use the Delegate version that wrote them, or a newer one.",
	InteractionUnavailable:    "This task has no interaction that this command can use in its current state. Run delegate status with its ID.",
	InteractionConflict:       "The message conflicts with what the task already recorded. Read the task's events, then send a new message with a new ID.",
	InteractionClosed:         "The task no longer takes messages because its interaction has ended. Run delegate status with its ID.",
	InteractionRequestInvalid: "The task did not accept the message as written. Correct the message before sending it again.",
	LogObjectReplaced:         "The log file was replaced since this cursor was issued. Read the log again without a cursor.",
	LogTruncated:              "The log file is shorter than this read expects. Read the log again from the start, without a cursor.",
	InvalidCursor:             "The cursor does not belong to this read. Run the read again without a cursor.",
	ResultUnavailable:         "The task has no committed result to read. Run delegate status with its ID.",
	Cancelled:                 "The command was cancelled before it finished.",
	ObservationFailed:         "Delegate could not complete this command for a reason that this result does not name. Run delegate doctor --json with the same root, then report this failure.",
}

// reasonMessages replace a code's text where the reason asks for something else.
var reasonMessages = map[string]string{
	RequestAlreadyAnswered: "Another reply already answered this request. Read the task's events for the current request.",
	MessageTooLarge:        "The message is too large to be saved whole. Send a shorter message with a new ID.",
	OptionValuesNotShown:   "The question's options have values that this read did not show. Answer it with delegate reply.",
	AnswerIsOptionLabel:    "The answer is an option's label. Send that option's value in a new message.",
	AnswersDoNotMatch:      "The answers do not fit the questions: one is missing, unknown or not allowed. Send corrected answers in a new message.",
	QuestionReplaced:       "The task has asked another question since the one that this reply names. Read the task's events for the current question.",
	QuestionNeedsAnswer:    "This question cannot be declined or cancelled. Send an answer in a new message.",
}

// ConnectorNotEnabled is the reason code of a command that needs a connector
// contract on a state root where nobody enabled it.
const ConnectorNotEnabled = "connector_not_enabled"

const connectorNotEnabledMessage = "This state root does not have the connector contract that this command needs. Enabling it is a one-way change: read delegate context enable-connector --help first."
