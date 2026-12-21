package orphan

import (
	"os"
)

func start(path string, argv []string, attr *os.ProcAttr) error {
	p, err := os.StartProcess(path, argv, attr)
	if err != nil {
		return err
	}
	return p.Release()
}

var other = os.StartProcess // want "ownership/orphan os.StartProcess outside the deliberate orphan launcher"
