package retargetsocket

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// privateSocketPath returns the socket the runtime selected for a private
// supervisor binding; fixtures never assume its basename.
func privateSocketPath(t *testing.T, binding supervisorref.SupervisorRef) string {
	t.Helper()
	path, found := strings.CutPrefix(binding.Endpoint, "unix:")
	if !found {
		t.Fatalf("private supervisor endpoint %q is not a unix socket", binding.Endpoint)
	}
	return path
}

// Path is a distinct sibling of the binding's actual
// socket. The one-byte name is never longer than the runtime-selected
// basename, so it fits whichever socket layout the runtime chose.
func Path(t *testing.T, binding supervisorref.SupervisorRef) string {
	t.Helper()
	return filepath.Join(filepath.Dir(privateSocketPath(t, binding)), "n")
}

// Config moves the private config's socket from the
// binding's actual endpoint to Path.
func Config(t *testing.T, config []byte, binding supervisorref.SupervisorRef) []byte {
	t.Helper()
	predecessor := privateSocketPath(t, binding)
	const key = "unix_socket_path: "
	from := key + strconv.Quote(predecessor)
	if strings.Count(string(config), from) != 1 {
		t.Fatalf("private supervisor fixture did not contain the predecessor socket %q exactly once", predecessor)
	}
	return []byte(strings.Replace(string(config), from, key+strconv.Quote(Path(t, binding)), 1))
}
