package historicalcommand

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
)

func Count(t *testing.T, commandLog string, command string) int {
	t.Helper()
	return strings.Count(string(testfile.Read(t, commandLog)), " "+command+"\n")
}
