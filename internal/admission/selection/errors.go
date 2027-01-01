package selection

import (
	"errors"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ErrNoReadyProvider reports that automatic selection refused every provider.
var ErrNoReadyProvider = errors.New("no provider is ready for the requested delegation")

// NoReadyProvider reports whether that refusal, with the class or permission
// detail that selection adds to it, is the whole error.
func NoReadyProvider(err error) bool {
	return errors.Is(err, ErrNoReadyProvider) && prooferr.AllErrorCauses(err, func(cause error) bool {
		var permission *providerpermission.UnsupportedPermissionError
		return errors.Is(cause, ErrNoReadyProvider) || errors.Is(cause, providercontract.ErrAuthenticationBlocked) || errors.As(cause, &permission)
	})
}
