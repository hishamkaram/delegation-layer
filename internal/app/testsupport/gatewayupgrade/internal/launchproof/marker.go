package launchproof

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func Marker(request guiupgrade.Request, name string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(request.Profile, ".gui-upgrade", request.Invocation, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var marker struct {
		Invocation string `json:"invocation"`
	}
	if err = json.Unmarshal(data, &marker); err != nil || marker.Invocation != request.Invocation {
		return false, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return true, nil
}

func ReadResult(request guiupgrade.Request, code int) (bool, error) {
	data, err := os.ReadFile(filepath.Join(request.Profile, ".gui-upgrade", request.Invocation, "result.json"))
	if errors.Is(err, os.ErrNotExist) && code != 0 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var result guiupgrade.Result
	if err = json.Unmarshal(data, &result); err != nil || result.Invocation != request.Invocation || result.ExitCode != code {
		return false, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	return true, nil
}
