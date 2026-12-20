package commandhelp

import (
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
)

func Present(path []string, stdout, stderr io.Writer) int {
	text, err := commandparser.HelpText(path)
	if err != nil {
		return commandoutput.CLIError(stderr, err, 2)
	}
	if _, err = io.WriteString(stdout, text); err != nil {
		return 1
	}
	return 0
}

func UsageError(args []string, stderr io.Writer, err error) int {
	if _, writeErr := fmt.Fprintf(stderr, "error: %v\n\n%s", err, commandparser.CommandUsage(args)); writeErr != nil {
		return 1
	}
	return 2
}
