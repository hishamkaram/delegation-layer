package ownerrpc

import (
	"io"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
)

// upgradeContactWriter records the actual write call, including partial writes.
// Validation/encoding failures before Write do not create an unknown outcome.
type upgradeContactWriter struct {
	writer    io.Writer
	attempted bool
}

func (w *upgradeContactWriter) Write(data []byte) (int, error) {
	w.attempted = true
	return w.writer.Write(data)
}

// WriteUpgrade reports whether the transport saw a write, even on a partial failure.
func WriteUpgrade(destination io.Writer, request ownerframe.OwnerUpgradeRequest) (bool, error) {
	writer := upgradeContactWriter{writer: destination}
	err := ownerframe.WriteOwnerFrame(&writer, request)
	return writer.attempted, err
}
