package commandclass

import (
	"errors"
	"io"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Classification is the single whole-error classification of a supervisor
// command error. The control owner's wire encoding and private endpoint
// readiness both consume it, so an independent fault can never be reported as
// an ordinary completion on one path and as a fault on the other. It reads
// only error identities, never error text. errno is set only for
// Errno.
type Classification struct {
	Kind  Kind
	Errno syscall.Errno
}

type Kind uint8

const (
	// Operational is any tree with an independent fault: a
	// reader, protocol, capture, signal, or mixed exit and errno leaf.
	Operational Kind = iota
	// Exit is exactly one natural nonzero exit, optionally
	// with the bounded empty-status pair ErrUnknown and io.EOF that the status
	// parser reports for a stream with no JSON value.
	Exit
	// Errno is exactly one errno, including through its
	// standard path, syscall, or network wrappers, and nothing else.
	Errno
)

// commandCompletionLeaves counts the leaves of one error tree. ErrControlLimit
// is counted but does not change the classification; callers carry or reject
// it explicitly.
type commandCompletionLeaves struct {
	exits   int
	errnos  int
	unknown int
	eof     int
	errno   syscall.Errno
}

func (leaves *commandCompletionLeaves) accept(cause error) bool {
	var exited interface {
		ExitCode() int
		Exited() bool
	}
	var errno syscall.Errno
	switch {
	case errors.As(cause, &exited):
		leaves.exits++
		return exited.Exited() && exited.ExitCode() > 0
	case errors.As(cause, &errno):
		leaves.errnos++
		leaves.errno = errno
		return true
	case errors.Is(cause, protocol.ErrUnknown):
		leaves.unknown++
		return true
	case errors.Is(cause, io.EOF):
		leaves.eof++
		return true
	default:
		return errors.Is(cause, protocol.ErrControlLimit)
	}
}

// Classify classifies err as a whole.
func Classify(err error) Classification {
	var leaves commandCompletionLeaves
	if !prooferr.AllErrorCauses(err, leaves.accept) {
		return Classification{Kind: Operational}
	}
	switch {
	case leaves.exits == 1 && leaves.errnos == 0 && leaves.unknown == leaves.eof && leaves.unknown <= 1:
		return Classification{Kind: Exit}
	case leaves.errnos == 1 && leaves.exits == 0 && leaves.unknown == 0 && leaves.eof == 0:
		return Classification{Kind: Errno, Errno: leaves.errno}
	default:
		return Classification{Kind: Operational}
	}
}
