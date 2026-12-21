package exchange

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
)

// Complete keeps an acknowledged result independent from late
// observation cancellation. Only a failed exchange needs the context-race cause.
func Complete(verified bool, reply ownerframe.OwnerReply, exchangeErr, contextErr, cleanupErr error) (ownerframe.OwnerReply, error) {
	if exchangeErr != nil {
		exchangeErr = errors.Join(exchangeErr, contextErr)
	}
	resultErr := errors.Join(exchangeErr, cleanupErr)
	if resultErr == nil {
		return reply, nil
	}
	if !verified {
		reply = ownerframe.OwnerReply{}
	}
	return reply, Error{cause: resultErr}
}

// Redact contact diagnostics while preserving all causes for classification.
type Error struct{ cause error }

func (Error) Error() string   { return "infrastructure owner contact failed" }
func (e Error) Unwrap() error { return e.cause }

// Redact preserves a cause for classification without printing it.
func Redact(cause error) error { return Error{cause: cause} }
