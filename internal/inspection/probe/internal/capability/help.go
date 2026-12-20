package capability

import (
	"errors"
	"fmt"

	providerhelp "github.com/hishamkaram/delegation-layer/internal/provider/help"
)

// errRuntimeProbe is the fixed failure crossing the inspection-worker
// boundary. Provider output and process diagnostics never become control data.
var errRuntimeProbe = errors.New("provider runtime capability unavailable")

func Failure(reason string) error {
	if reason == "" {
		return errRuntimeProbe
	}
	return fmt.Errorf("%w: %s", errRuntimeProbe, reason)
}

// Help returns a caller-owned copy only when both streams together advertise every required flag.
func Help(required []string, stdout, stderr []byte) ([]byte, error) {
	for _, flag := range required {
		if !providerhelp.ContainsCLIFlag(stdout, flag) && !providerhelp.ContainsCLIFlag(stderr, flag) {
			return nil, Failure("missing-required-flag-" + flag)
		}
	}
	help := make([]byte, 0, len(stdout)+len(stderr))
	help = append(help, stdout...)
	help = append(help, stderr...)
	return help, nil
}
