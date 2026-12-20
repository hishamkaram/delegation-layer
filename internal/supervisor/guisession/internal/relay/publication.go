package relay

import (
	"errors"
	"io/fs"
	"os"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	sessionenv "github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/environment"
)

func DiscardEnvironment(dir *os.Root) error {
	if err := dir.Remove(environmentName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// TakeEnvironment reads the caller's raw environment and removes it, so
// inherited values exist on disk only until the helper starts.
func TakeEnvironment(dir *os.Root) ([]string, error) {
	data, err := readBounded(dir, environmentName, sessionenv.MaxBytes)
	if err != nil {
		return nil, err
	}
	if err = dir.Remove(environmentName); err != nil {
		return nil, err
	}
	return sessionenv.Decode(data)
}

func WriteClaim(dir *os.Root, bootID string, self processidentity.ProcessRef) error {
	return writeRecord(dir, claimName, Claim{Version: Version, BootID: bootID, PID: self.PID(), StartToken: self.StartToken()})
}

func WriteResult(dir *os.Root, published Result) error {
	return writeRecord(dir, resultName, published)
}
