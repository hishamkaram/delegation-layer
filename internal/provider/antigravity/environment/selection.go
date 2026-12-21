package environment

import (
	"slices"
)

func Select(caller, recorded []string) []string {
	if recorded != nil {
		return recorded
	}
	return caller
}

func WritableRoots(current, recorded []string) []string {
	if len(recorded) != 0 {
		return slices.Clone(recorded)
	}
	return current
}
