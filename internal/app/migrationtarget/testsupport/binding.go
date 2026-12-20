package testsupport

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Binding(root, label string, private bool) supervisorref.SupervisorRef {
	base := filepath.Join(root, "supervisor-"+label)
	configPath := filepath.Join(base, "pueue.yml")
	if private {
		configPath = supervisorroot.ConfigPath(root)
		base = filepath.Dir(configPath)
	}
	return supervisorref.SupervisorRef{
		ClientExecutable:     filepath.Join(base, "pueue"),
		ClientSHA256:         strings.Repeat("a", 64),
		DaemonExecutable:     filepath.Join(base, "pueued"),
		DaemonSHA256:         strings.Repeat("b", 64),
		ResolutionOS:         "linux",
		ResolutionHome:       filepath.Join(root, "home"),
		ResolutionDataLocal:  filepath.Join(root, "data-local"),
		ResolutionConfig:     filepath.Join(root, "config"),
		ResolutionRuntime:    filepath.Join(root, "runtime"),
		ResolutionUsername:   "fixture",
		ResolvedConfigSHA256: taskdigest.ComputeSHA256([]byte("resolved-config:" + label)),
		Endpoint:             "unix:" + filepath.Join(base, "run", "pueue.sock"),
		ConfigPath:           configPath,
		ConfigDigest:         taskdigest.ComputeSHA256([]byte("config:" + label)),
		ObservedVersion:      "pueue 4.0.4",
	}
}
