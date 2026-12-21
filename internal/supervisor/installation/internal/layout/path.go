package layout

import (
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/pathsearch"
)

func LookPath(environment []string, name string) (string, error) {
	if environment == nil {
		return exec.LookPath(name)
	}
	return pathsearch.LookPath(name, environment)
}
