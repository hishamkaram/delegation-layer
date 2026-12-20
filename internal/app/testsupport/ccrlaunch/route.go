package ccrlaunch

import (
	"slices"
	"testing"
)

func Require(t *testing.T, route bool, arguments []string) {
	t.Helper()
	routePrefix := []string{"launch", "--resume-route"}
	modeledPrefix := []string{"launch", "--model", "fixture-alias", "--auth-mode", "provider-only"}
	switch {
	case route && (!slices.Equal(arguments[:min(len(arguments), 2)], routePrefix) || slices.Contains(arguments, "--model")):
		t.Errorf("route-preserving successor lost --resume-route or forwarded a model (%d launch arguments)", len(arguments))
	case !route && !slices.Equal(arguments[:min(len(arguments), 5)], modeledPrefix):
		t.Errorf("modeled successor lost its explicit model and provider-only auth (%d launch arguments)", len(arguments))
	}
}
