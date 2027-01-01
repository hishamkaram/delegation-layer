package taskread

// publicMessages state what failed and one next step for each code. A failure
// whose owner knows the exact cause carries its own Message instead.
var publicMessages = map[Code]string{
	InvalidRequest:            "The request is not valid for this read. Correct it using the command's --help, then run it again.",
	RootMismatch:              "The selected state root is not the one that --expected-root names. Check --root, or run delegate context inspect --json for the current token.",
	TaskNotFound:              "This state root has no task with the given ID. Check the task ID and --root.",
	TaskPruned:                "Retention removed this task's history, so its records can no longer be read.",
	EvidenceInvalid:           "The task exists, but its saved records are missing, changed or contradict each other. Keep them and report this failure.",
	SupervisorUnavailable:     "Delegate could not observe the task supervisor, so the task's current state is unknown. Run delegate supervisor status --json with the same root.",
	ObservationTimeout:        "The task supervisor did not answer in time. Run the same read again later.",
	ControlBusy:               "Another Delegate command holds a lock that this read needs. Run the same read again later.",
	UnsupportedFeature:        "These records use a format that this Delegate does not support. Use the Delegate version that wrote them, or a newer one.",
	InteractionUnavailable:    "This task cannot take a message in its current state. Run delegate status with its ID.",
	InteractionConflict:       "Another reply already answered this request. Read the task's events for the current request.",
	InteractionClosed:         "The task no longer takes messages because its turn has ended. Run delegate status with its ID.",
	InteractionRequestInvalid: "The task did not accept the message as written. Correct the message before sending it again.",
	LogObjectReplaced:         "The log file was replaced since this cursor was issued. Read the log again without a cursor.",
	LogTruncated:              "The log file is shorter than this cursor expects. Read the log again without a cursor.",
	InvalidCursor:             "The cursor does not belong to this read. Run the read again without a cursor.",
	ResultUnavailable:         "The task has no committed result to read. Run delegate status with its ID.",
	Cancelled:                 "The read was cancelled before it finished.",
	ObservationFailed:         "Delegate could not read the saved records. Check the permissions and disk of the state root, then report this failure.",
}

// reasonMessages replace a code's text where the reason asks for something else.
var reasonMessages = map[string]string{
	MessageTooLarge:      "The message is too large to be saved whole. Send a shorter message with a new ID.",
	OptionValuesNotShown: "The question's options have values that this read did not show. Answer it with delegate reply.",
	AnswerIsOptionLabel:  "The answer is an option's label. Send that option's value in a new message.",
	AnswersDoNotMatch:    "The answers do not fit the questions: one is missing, unknown or not allowed. Send corrected answers in a new message.",
	QuestionNeedsAnswer:  "This question cannot be declined or cancelled. Send an answer in a new message.",
}

// ConnectorNotEnabled is the reason code of a read that needs the connector
// contract on a state root where nobody enabled it.
const ConnectorNotEnabled = "connector_not_enabled"

const connectorNotEnabledMessage = "Connector reads are not enabled for this state root. Enabling is a one-way change: read delegate context enable-connector --help first."
