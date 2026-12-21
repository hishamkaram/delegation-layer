package daemonpid

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	pueueconfigpath "github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	pueuepath "github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	queueconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Require(root string, binding supervisorref.SupervisorRef, reference processidentity.ProcessRef) error {
	data, err := os.ReadFile(binding.ConfigPath)
	if err != nil {
		return err
	}
	config, err := queueconfig.ParseConfig(data)
	if err != nil {
		return err
	}
	resolution := pueuepath.Context{
		OS: binding.ResolutionOS, Home: binding.ResolutionHome,
		DataLocalDirectory: binding.ResolutionDataLocal, ConfigDirectory: binding.ResolutionConfig,
		RuntimeDirectory: binding.ResolutionRuntime, Username: binding.ResolutionUsername, Cwd: binding.ResolutionCwd,
	}
	resolved, err := pueueconfigpath.Resolve(config, resolution)
	if err != nil {
		return err
	}
	if err = resolved.ValidateIsolation(filepath.Join(root, ".supervisor")); err != nil {
		return err
	}
	return requireRuntimeRestartCLIPIDRecord(resolved.PIDPath, reference)
}

func requireRuntimeRestartCLIPIDRecord(path string, reference processidentity.ProcessRef) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if reference == (processidentity.ProcessRef{}) {
			return nil
		}
		present, observeErr := processwatch.ProcessPresent(reference)
		if observeErr == nil && !present {
			return nil
		}
		return errors.Join(errors.New("pending daemon PID record absence is unverified"), observeErr)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 128 || reference == (processidentity.ProcessRef{}) {
		return infraorigin.ErrIdentity
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 128 || strings.TrimSpace(string(data)) != fmt.Sprint(reference.PID()) {
		return prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return nil
}
