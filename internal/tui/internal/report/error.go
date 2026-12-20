package report

import (
	"fmt"
	"io"
)

func Error(output io.Writer, text string, code int) int {
	if _, err := fmt.Fprintln(output, "delegate: "+text); err != nil {
		return 1
	}
	return code
}
