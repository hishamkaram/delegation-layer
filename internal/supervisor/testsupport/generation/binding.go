package generation

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func GenerationBinding(root, label string) supervisorref.SupervisorRef {
	base := filepath.Dir(supervisorroot.ConfigPath(root))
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
		ConfigPath:           supervisorroot.ConfigPath(root),
		ConfigDigest:         taskdigest.ComputeSHA256([]byte("config:" + label)),
		ObservedVersion:      "pueue 4.0.4",
	}
}
