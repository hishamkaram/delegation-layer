package commandclass

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func CompletedExit(err error) bool {
	var exited interface {
		ExitCode() int
		Exited() bool
	}
	return errors.As(err, &exited) && exited.Exited()
}

func Acknowledgment(result transport.CommandResult, err error) *bool {
	if errors.Is(err, protocol.ErrControlLimit) || !result.Started {
		return nil
	}
	if err == nil && result.ExitCode == 0 {
		acknowledged := true
		return &acknowledged
	}
	if CompletedExit(err) {
		acknowledged := false
		return &acknowledged
	}
	return nil
}
