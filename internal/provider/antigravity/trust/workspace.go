package trust

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
)

func Validate(trusted []string, workspace string) error {
	matched := false
	for _, path := range trusted {
		canonical, err := config.CanonicalizePath(path)
		if err != nil || canonical != path {
			return agycontract.PolicyError("trusted workspace path is not canonical")
		}
		relative, err := filepath.Rel(path, workspace)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			matched = true
		}
	}
	if matched {
		return nil
	}
	return agycontract.PolicyError("workspace has no matching configured trust root")
}
