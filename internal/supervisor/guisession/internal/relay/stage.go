package relay

import (
	"errors"
	"os"
	"path/filepath"

	sessionenv "github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchd"
)

// Stage writes the complete request before any job can read it.
func Stage(area *os.Root, record Request, entries []string, runner string) (nonce string, resultErr error) {
	nonce, err := newNonce()
	if err != nil {
		return "", err
	}
	if err = area.Mkdir(nonce, 0o700); err != nil {
		return "", err
	}
	dir, err := area.OpenRoot(nonce)
	if err != nil {
		return nonce, err
	}
	defer func() { resultErr = errors.Join(resultErr, dir.Close()) }()
	environment, err := sessionenv.Encode(entries)
	if err != nil {
		return nonce, err
	}
	requestDir := filepath.Join(record.Root, AreaName, nonce)
	job, err := launchd.RenderJob(launchd.Label(nonce), runner, requestDir)
	if err != nil {
		return nonce, err
	}
	if err = writeRecord(dir, requestName, record); err != nil {
		return nonce, err
	}
	if err = writeOnce(dir, environmentName, environment); err != nil {
		return nonce, err
	}
	return nonce, writeOnce(dir, PlistName, job)
}
