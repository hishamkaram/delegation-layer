package oraclefixture

import (
	"os"
	"os/exec"
)

var launch = os.StartProcess // want "ownership/orphan os.StartProcess outside the deliberate orphan launcher"

func discard(cmd *exec.Cmd) error {
	return cmd.Process.Release() // want "ownership/orphan (*os.Process).Release outside the deliberate orphan launcher"
}
