package lifetimediag

import (
	"errors"
	"io"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
)

// GuardianFailure keeps the public guardian error and exit code
// generic and records the returned causes on one private operational line for
// the supervisor's captured log. Error text never reaches that line: wrapped
// messages may carry paths, arguments, or credentials. Only code-owned
// identities do.
func GuardianFailure(stderr io.Writer, cause error) int {
	if err := Write(stderr, "guardian", cause); err != nil {
		return 1
	}
	return commandoutput.CLIError(stderr, errors.New("task lifetime unavailable"), 1)
}
