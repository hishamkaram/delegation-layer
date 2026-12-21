package currentexec

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

func Resolve(executable string) (string, error) {
	if executable == "" {
		var err error
		executable, err = os.Executable()
		if err != nil {
			return "", err
		}
	}
	return verifiedexec.LocatePath(executable)
}
