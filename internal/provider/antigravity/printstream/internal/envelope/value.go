package envelope

const (
	ReadBufferSize      = 32 * 1024
	MaxSmallFieldBytes  = 4 * 1024
	MaxDiagnosticBytes  = 64 * 1024
	MaxNumberBytes      = 128
	ResponseBufferBytes = 32 * 1024
)

type UsageRecord struct {
	InputTokens     *int64
	OutputTokens    *int64
	ThinkingTokens  *int64
	TotalTokens     *int64
	CacheReadTokens *int64
	NumTurns        *int64
	DurationSeconds *string
}

type Envelope struct {
	Status                    string
	StatusSeen                bool
	ConversationID            string
	ConversationSeen          bool
	ResponseSeen              bool
	ResponseEmpty             bool
	ResponseNonWS             bool
	ErrorSeen                 bool
	ErrorText                 string
	AuthenticationUnavailable bool
	DurationSeconds           *string
	NumTurns                  *int64
	Usage                     *UsageRecord
}

type Result struct {
	Envelope  Envelope
	Semantic  error
	Operation error
}
