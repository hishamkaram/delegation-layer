package session

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pipath "github.com/hishamkaram/delegation-layer/internal/provider/pi/nativepath"
)

func defaultSessionDirectory(agentDir, workspace string) (string, error) {
	safeWorkspace := workspace
	if strings.HasPrefix(safeWorkspace, "/") || strings.HasPrefix(safeWorkspace, "\\") {
		safeWorkspace = safeWorkspace[1:]
	}
	safeWorkspace = strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(safeWorkspace)
	path := filepath.Join(agentDir, "sessions", "--"+safeWorkspace+"--")
	canonical, err := config.CanonicalizePath(path)
	if err != nil {
		return "", fmt.Errorf("%w: resolve default Pi session directory", picontract.ErrUnsupportedProfile)
	}
	if err = pipath.ValidateExistingDirectory(canonical, "Pi session"); err != nil {
		return "", err
	}
	return canonical, nil
}
