package result

import (
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/accounting"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/claude/answer"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
)

const (
	Success                         = "success"
	ErrorDuringExecution            = "error_during_execution"
	ErrorMaxTurns                   = "error_max_turns"
	ErrorMaxBudget                  = "error_max_budget_usd"
	ErrorMaxStructuredOutputRetries = "error_max_structured_output_retries"
)

var knownResultSubtypes = map[string]struct{}{
	Success:                         {},
	ErrorDuringExecution:            {},
	ErrorMaxTurns:                   {},
	ErrorMaxBudget:                  {},
	ErrorMaxStructuredOutputRetries: {},
}

// Record holds a decoded result. The enclosing stream owns attribution and settlement.
type Record struct {
	SessionID        string
	Subtype          string
	IsError          bool
	IsErrorSeen      bool
	Answer           string
	AnswerSeen       bool
	CurrentAnswer    answertext.Summary
	CurrentAnswerSet bool
	StopReason       string
	StopReasonSeen   bool
	StopReasonNull   bool
	Diagnostic       string
	ErrorsPresent    bool
	Usage            accounting.Usage
}

func validDiagnostic(value string) bool {
	return len(value) <= clcontract.MaxEventLineBytes && !strings.ContainsRune(value, '\x00') && utf8.ValidString(value)
}
