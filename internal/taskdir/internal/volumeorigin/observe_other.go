//go:build !darwin

package volumeorigin

import "os"

// Other systems keep exact device checks and cannot validate a Darwin record.
func Observe(_ *os.File, _ Directory) (Observation, bool, error) {
	return Observation{}, false, nil
}
