package exchange

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func ReplyCause(code ownerframe.OwnerReplyCode) error {
	switch code {
	case ownerframe.OwnerOK:
		return nil
	case ownerframe.OwnerPending:
		return infraprotocol.ErrOwnerPending
	case ownerframe.OwnerBusy:
		return infraprotocol.ErrOwnerBusy
	case ownerframe.OwnerStarting:
		return startcontention.InProgress(task.ErrLockBusy)
	case ownerframe.OwnerIncompatible:
		return infraprotocol.ErrOwnerIncompatible
	case ownerframe.OwnerTimeout:
		return errors.Join(infraprotocol.ErrOwnerRequest, context.DeadlineExceeded)
	case ownerframe.OwnerRefused, ownerframe.OwnerFault:
		return infraprotocol.ErrOwnerRequest
	}
	return infraorigin.ErrIdentity
}
