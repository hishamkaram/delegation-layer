package peer

import (
	"os"
	"os/user"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/sshconfig"
	"github.com/hishamkaram/delegation-layer/internal/sshtransport"
)

func Load(file string) (*sshconfig.Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	current, err := user.Current()
	if err != nil {
		return nil, err
	}
	return sshconfig.Load(sshconfig.Options{Home: home, LocalUser: current.Username, ConfigFile: file})
}

func Recorded(root string, intent remoteprotocol.Intent, environment []string) (remote.Coordinator, error) {
	configuration, err := Load(intent.SSHConfig)
	if err != nil {
		return remote.Coordinator{}, err
	}
	connection, err := configuration.Resolve(intent.Device)
	if err != nil {
		return remote.Coordinator{}, err
	}
	if connection.HostName != intent.Destination.Host || connection.Port != intent.Destination.Port || connection.User != intent.Destination.User {
		return remote.Coordinator{}, remoteprotocol.ErrIdentity
	}
	exchange := sshExchange{connection: connection, options: sshtransport.Options{KnownHostsFile: filepath.Join(root, "remote-known_hosts"), PinnedHostKey: intent.Destination.HostKey, DelegateExecutable: intent.Executable, Environment: environment}}
	return remote.Coordinator{Exchange: exchange}, nil
}
