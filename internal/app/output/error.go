package output

import (
	"fmt"
	"io"
)

func CLIError(w io.Writer, err error, code int) int {
	if err == nil {
		return code
	}
	_, writeErr := fmt.Fprintf(w, "error: %v\n", err)
	if writeErr != nil {
		return 1
	}
	return code
}

func ProviderError(w io.Writer, err error) int {
	if err == nil {
		return 0
	}
	if _, writeErr := fmt.Fprintf(w, "error: %v\n", err); writeErr != nil {
		return 1
	}
	return 1
}
