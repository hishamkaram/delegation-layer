package environment

import (
	"errors"
	"strings"
)

func Validate(environment []string) error {
	if environment == nil {
		return errors.New("supervisor fixture environment must be an explicit array")
	}
	seen := make(map[string]bool)
	for _, value := range environment {
		key, _, found := strings.Cut(value, "=")
		if !found || key == "" || strings.ContainsRune(value, '\x00') || seen[key] {
			return errors.New("supervisor fixture environment contains an invalid or duplicate entry")
		}
		seen[key] = true
	}
	return nil
}

func Clone(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}
