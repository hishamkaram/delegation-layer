package failureview

// Failure gives an agent a stable recovery decision without
// exposing supervisor paths or raw process diagnostics.
type Failure struct {
	Code            string      `json:"code"`
	ReasonCode      string      `json:"reason_code,omitempty"`
	Stage           string      `json:"stage"`
	NextAction      string      `json:"next_action"`
	RecoveryCommand string      `json:"recovery_command,omitempty"`
	Inspection      *Inspection `json:"inspection,omitempty"`
	// RetryAfterSeconds is an advisory delay for a retry_later next action.
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
	// WinnerMessageID names the reply that already answered the request.
	WinnerMessageID string `json:"winner_message_id,omitempty"`
}

// WithoutWinner copies a failure for a reader that rejects unknown fields.
func (f *Failure) WithoutWinner() *Failure {
	if f == nil {
		return nil
	}
	projection := *f
	projection.WinnerMessageID = ""
	return &projection
}

// Inspection retains bounded, path-free evidence about an
// admission inspection failure. The task ID addresses its durable journal
// under the caller's existing state root without exposing that root.
type Inspection struct {
	Class         string `json:"class"`
	DeadlineState string `json:"deadline_state"`
	JournalTaskID string `json:"journal_task_id,omitempty"`
}

// fixedDetailPublicError presents a refusal with its fixed detail while
// keeping the complete command error as its cause.
type fixedDetailPublicError struct {
	message string
	cause   error
}

func (e *fixedDetailPublicError) Error() string { return e.message }

func (e *fixedDetailPublicError) Unwrap() error { return e.cause }

func Fixed(message string, cause error) error {
	return &fixedDetailPublicError{message: message, cause: cause}
}

var dispatchFailureMessages = map[string]string{
	"retry_later":                        "Delegate's private supervisor has a pending restart. Observe its status before retrying the same admission.",
	"team_selection_invalid":             "The requested Team or Member cannot be selected. Inspect its scope, project and current definition; correct the request before trying again.",
	"team_catalog_unavailable":           "Delegate could not read the Team catalog or verify its project context. Inspect the catalog and project before retrying; no replacement Member was selected.",
	"invalid_request":                    "Delegate could not accept the dispatch request.",
	"unsupported_option":                 "The selected provider does not support one of the requested options.",
	"unsupported_permission":             "The selected provider cannot honor the requested execution permission. Choose an explicitly supported mode.",
	"unsupported_cwd_encoding":           "The selected provider protocol cannot preserve the requested cwd bytes. Choose a provider protocol with byte-path support.",
	"unsupported_brief_encoding":         "An interactive task needs a UTF-8 brief. Save the brief as UTF-8, or pass --interactive=false if the provider accepts other encodings.",
	"task_request_conflict":              "The dispatch request conflicts with an existing immutable task.",
	"task_identity_mismatch":             "Delegate could not verify the saved task identity.",
	"supervisor_migration_blocked":       "Delegate found active work on an older private supervisor and could not migrate it safely.",
	"supervisor_migration_unsupported":   "Delegate found an external supervisor binding that it must not stop or migrate.",
	"supervisor_owner_incompatible":      "Delegate's running infrastructure owner does not match the required installation; state was preserved.",
	"supervisor_upgrade_required":        "Delegate found supervisor state that requires safe migration before dispatch.",
	"supervisor_setup_failed":            "Delegate could not prepare its private task supervisor.",
	"provider_preparation_failed":        "Delegate could not prepare the selected provider. Run delegate preflight --provider ID with the same options; if it shows no refusal, report this failure with its stage.",
	"dispatch_failed":                    "Delegate could not complete the operation. Report this failure with its stage, which names the step that failed.",
	"provider_preflight_failed":          "Delegate could not complete provider preflight.",
	"delegate_installation_incomplete":   "The Delegation Layer installation is incomplete.",
	"provider_unavailable":               "The selected provider is not available in this environment.",
	"task_submission_uncertain":          "Delegate created the task record but could not confirm submission. Check its status before taking further action.",
	"task_launch_uncertain":              "Delegate recorded the exact supervisor task but could not confirm that it was enqueued. Check its status to resume the staged launch.",
	"task_submission_preparation_failed": "Delegate created the task record but could not prepare it for submission. Check its status before taking further action.",
	"task_operation_failed":              "Delegate could not safely inspect or reuse the saved task. Check its status before taking further action.",
	"state_root_unavailable":             "Delegate could not access the saved task state. Stop and report this failure.",
	"continuation_unavailable":           "Delegate could not load or validate the predecessor for continuation. Stop and report this failure.",
	"predecessor_pruned":                 "The predecessor task's history was pruned by retention, so it cannot be continued. Continue a retained task or dispatch a new one.",
	"task_pruned":                        "This task ID was consumed by a task whose history was pruned by retention; it can never be admitted again. Choose a new task ID.",
	"unsupported_continuation":           "The selected provider does not support resumable continuation. Stop and report this limitation.",
	"workspace_busy":                     "The managed workspace is still in use or awaiting capture. Observe its workspace status.",
	"workspace_provision_pending":        "Delegate is preparing the managed workspace. Observe its workspace status before retrying the same request.",
	"workspace_released":                 "The managed workspace was released and cannot accept another turn.",
	"workspace_identity_changed":         "Delegate could not verify the managed workspace identity. Its files were retained.",
	"workspace_preparation_failed":       "Delegate could not prepare the managed workspace. Stop and report this failure; its saved evidence was retained.",
	"resource_pressure":                  "Delegate refused new work because resource pressure was confirmed.",
}

// GenericMessage is the neutral public text for a failure code without a
// specific message. It names no command, so every command may present it.
const GenericMessage = "Delegate could not complete the operation."

func Message(code string) string {
	if message, ok := dispatchFailureMessages[code]; ok {
		return message
	}
	return GenericMessage
}
