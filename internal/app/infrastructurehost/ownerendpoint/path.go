package ownerendpoint

import (
	"runtime"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"

	pueuesocket "github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
)

// The application shares one native endpoint budget before acceptance and in
// the executing child; the infrastructure owner retains the canonical encoder.
func Validate(root string) error {
	return pueuesocket.ValidateBytes(runtime.GOOS, infrastartup.OwnerEndpointPathBytes(root))
}
