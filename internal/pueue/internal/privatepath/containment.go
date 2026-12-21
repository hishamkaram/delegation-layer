package privatepath

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Within(base, path string) error {
	relative, err := filepath.Rel(base, path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return protocol.ErrBinding
	}
	return nil
}
