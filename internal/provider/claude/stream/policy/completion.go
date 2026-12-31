package policy

// Completion selects the versioned interpretation of Claude root
// results. Its zero value is the frozen policy bound to every current-wire
// reference sealed before completion attribution existed.
type Completion uint8

const (
	// Single keeps the frozen pre-attribution behavior: one
	// result for print evidence and the latest root result for interactive-v3.
	Single Completion = iota
	// Unscoped is the attributed policy as first admitted:
	// every assistant or user message after the principal result opens a root
	// follow-up cycle, whatever its parent_tool_use_id. It is frozen for the
	// retained references sealed under it and is never a fresh default.
	Unscoped
	// Scoped selects the caller's principal result and
	// admits later provider-native background notification cycles in the same
	// invocation only when each one is attributed and settled. Only root
	// messages take part in cycles; nested agent messages are validated and
	// otherwise excluded, and an invalid message scope is malformed. A resumed
	// session's empty zero-turn leading acknowledgements may precede the
	// caller's result without owning it.
	Scoped
	// Advisory is the frozen scoped reducer over
	// the advisory wire projection of the admitted revision. Only session identity
	// and the requested native permission are init authority, opaque payloads
	// are not checked for unique keys, unknown content blocks are opaque, and
	// an unknown completion reason is an unsupported completion.
	Advisory
	// FollowUp exposes every accepted root answer.
	FollowUp
	// Projection is the frozen follow-up policy of the
	// projection revisions: it exposes every accepted root answer but, sealed
	// before failed-request classification, keeps a failed final request
	// malformed and never correlates a quota.
	Projection
	// Authentication adds structured root authentication
	// diagnosis while retaining the follow-up verdict and answer policy.
	Authentication
	// Guidance adds messages sent while the task runs: their results are
	// answers, their echoes are receipts, and only an explicitly idle session
	// ends the task.
	Guidance
)
