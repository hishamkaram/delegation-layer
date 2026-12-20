package environment

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	Mode               = "environment-probe"
	ModeArgumentPrefix = "delegate-helper-mode="
	MarkerName         = "DELEGATE_TEST_INHERITED_MARKER"
)

// RequestedMode reads the child's mode from the recorded environment, then from a
// positional argument for launches whose environment is deliberately empty.
func RequestedMode() string {
	if mode := os.Getenv("DELEGATE_EXECUTION_HELPER"); mode != "" {
		return mode
	}
	for _, argument := range os.Args[1:] {
		if mode, found := strings.CutPrefix(argument, ModeArgumentPrefix); found {
			return mode
		}
	}
	return ""
}

// Write reports only the synthetic marker and PWD, never the
// child environment as a whole.
func Write(out io.Writer) error {
	_, err := fmt.Fprintf(out, "marker=%s\npwd=%s\n", probeValue(MarkerName), probeValue("PWD"))
	return err
}

func probeValue(name string) string {
	if value, found := os.LookupEnv(name); found {
		return value
	}
	return "unset"
}
