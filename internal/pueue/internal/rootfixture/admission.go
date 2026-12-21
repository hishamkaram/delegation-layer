package rootfixture

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func AdmissionBinding(root string) supervisorref.SupervisorRef {
	binding := testsupport.ValidBinding()
	binding.ConfigPath = supervisorroot.ConfigPath(root)
	binding.Endpoint = "unix:" + filepath.Join(root, privatepath.SupervisorDirectory, "run", "pueue.sock")
	binding.DaemonExecutable = "/fixture/pueued"
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	return binding
}
